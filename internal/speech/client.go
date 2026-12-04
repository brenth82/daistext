package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const OpenAIModel = "gpt-realtime-2.1-mini"

type Client struct {
	base             *url.URL
	key, model       string
	openAI, realtime bool
}

func NewClient(endpoint, key, model string) (Client, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		endpoint = "https://api.openai.com/v1"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Client{}, errors.New("enter an HTTP or HTTPS speech endpoint without credentials, a query, or a fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/v1"
	} else {
		u.Path = strings.TrimSuffix(u.Path, "/audio/speech")
	}
	u.RawPath = ""
	openAI := strings.EqualFold(u.Hostname(), "api.openai.com")
	if openAI && u.Scheme != "https" {
		return Client{}, errors.New("the OpenAI endpoint requires HTTPS")
	}
	model = strings.TrimSpace(model)
	if openAI && model == "" {
		model = OpenAIModel
	}
	return Client{
		base: u, key: strings.TrimSpace(key), model: model,
		openAI: openAI, realtime: openAI && strings.HasPrefix(model, "gpt-realtime"),
	}, nil
}

func (c Client) NeedsKey() bool { return c.openAI && c.key == "" }

var speechHTTP = &http.Client{
	Timeout:       3 * time.Minute,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
}

func (c Client) request(ctx context.Context, method, path string, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base.JoinPath(path).String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	res, err := speechHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, fmt.Errorf("%s returned HTTP %s", path, res.Status)
	}
	return res, nil
}

func (c Client) Voices(ctx context.Context) ([]string, error) {
	if c.openAI {
		voices := "alloy ash ballad coral echo sage shimmer verse marin cedar"
		if !c.realtime {
			voices += " fable onyx nova"
			if c.model == "tts-1" || c.model == "tts-1-hd" {
				voices = "alloy echo fable nova onyx shimmer"
			}
		}
		return strings.Fields(voices), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.request(ctx, http.MethodGet, "audio/voices", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var list struct {
		Voices []string
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("read the server voice list: %w", err)
	}
	var voices []string
	seen := make(map[string]bool)
	for _, voice := range list.Voices {
		voice = strings.TrimSpace(voice)
		if voice != "" && !seen[voice] {
			voices = append(voices, voice)
			seen[voice] = true
		}
	}
	return voices, nil
}

// Split on paragraph, sentence, or word boundaries where possible, without splitting UTF-8.
func speechParts(text string) []string {
	const limit = 1800
	text = strings.TrimSpace(text)
	var parts []string
	for len(text) > limit {
		end := limit
		for !utf8.RuneStart(text[end]) {
			end--
		}
		for _, boundary := range []string{"\n\n", ". ", "! ", "? "} {
			if i := strings.LastIndex(text[:end], boundary); i >= limit/2 {
				end = i + len(boundary)
				break
			}
		}
		if i := strings.LastIndexFunc(text[:end], unicode.IsSpace); i >= limit/2 {
			end = i
		}
		parts = append(parts, strings.TrimSpace(text[:end]))
		text = strings.TrimSpace(text[end:])
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}

func (c Client) Write(ctx context.Context, dest, text, voice string, progress func(part, total int)) error {
	parts := speechParts(text)
	if len(parts) == 0 {
		return errors.New("no text selected")
	}
	if c.NeedsKey() {
		return errors.New("enter the OpenAI API key in speech settings")
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".daistext-speech-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()

	out := waveOutput{file: f}
	for i, part := range parts {
		if progress != nil {
			progress(i+1, len(parts))
		}
		if c.realtime {
			err = c.realtimePart(ctx, &out, part, voice)
		} else {
			err = c.httpPart(ctx, &out, part, voice)
		}
		if err != nil {
			return fmt.Errorf("generate speech for part %d of %d: %w", i+1, len(parts), err)
		}
	}
	if err := out.finish(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

func (c Client) httpPart(ctx context.Context, out *waveOutput, text, voice string) error {
	payload, err := json.Marshal(struct {
		Input  string `json:"input"`
		Model  string `json:"model,omitempty"`
		Voice  string `json:"voice,omitempty"`
		Format string `json:"response_format"`
	}{text, c.model, voice, "wav"})
	if err != nil {
		return err
	}
	res, err := c.request(ctx, http.MethodPost, "audio/speech", payload)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return out.appendWAV(res.Body)
}
