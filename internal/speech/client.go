package speech

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const OpenAIModel = "gpt-realtime-2.1-mini"

// Speech servers are often serverless (for example vLLM-Omni on Modal),
// where the first request pays a container start and model load that can
// take minutes, and a proxy may answer 502/503/504 while that happens.
// Each part request therefore gets a generous timeout and up to three
// retries after the initial attempt.
const (
	speechRequestTimeout = 10 * time.Minute
	maxSpeechAttempts    = 4 // initial attempt plus three retries
	maxPartAudioBytes    = 256 << 20
)

// Backoff before retry 1, 2, and 3. A server Retry-After hint longer than
// the scheduled delay wins, capped so a bad hint cannot stall a conversion.
var speechRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}

const maxRetryAfter = 60 * time.Second

// retrySleep waits between attempts; tests replace it to stay fast.
var retrySleep = func(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type Client struct {
	base             *url.URL
	key, model       string
	openAI, realtime bool

	// OnRetry, if set, is called before each retry of a part request with
	// the part number, total parts, the upcoming attempt number (2..4),
	// the maximum attempts, the error that prompted the retry, and the
	// delay before the next attempt. It runs on the conversion goroutine.
	OnRetry func(part, total, attempt, maxAttempts int, err error, delay time.Duration)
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
	Timeout:       speechRequestTimeout,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
}

// httpStatusError keeps the status code and any Retry-After hint so the
// retry logic can tell a cold-start proxy error from a configuration error.
type httpStatusError struct {
	path       string
	status     string
	code       int
	retryAfter time.Duration
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("%s returned HTTP %s", e.path, e.status)
}

func parseRetryAfter(header string) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || seconds <= 0 {
		return 0
	}
	return min(time.Duration(seconds)*time.Second, maxRetryAfter)
}

// retryableRequestError reports whether a failed request is worth retrying:
// network errors and timeouts, plus HTTP 408, 429, and 5xx. Other 4xx
// responses and TLS certificate failures are configuration problems that
// retrying cannot fix.
func retryableRequestError(err error) bool {
	var statusErr *httpStatusError
	if errors.As(err, &statusErr) {
		return statusErr.code == http.StatusRequestTimeout ||
			statusErr.code == http.StatusTooManyRequests ||
			statusErr.code >= 500
	}
	var certErr x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var authorityErr x509.UnknownAuthorityError
	if errors.As(err, &certErr) || errors.As(err, &hostErr) || errors.As(err, &authorityErr) {
		return false
	}
	return true
}

func retryDelay(attempt int, err error) time.Duration {
	delay := speechRetryDelays[min(attempt-1, len(speechRetryDelays)-1)]
	var statusErr *httpStatusError
	if errors.As(err, &statusErr) && statusErr.retryAfter > delay {
		delay = statusErr.retryAfter
	}
	return delay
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
		retryAfter := parseRetryAfter(res.Header.Get("Retry-After"))
		res.Body.Close()
		return nil, &httpStatusError{path: path, status: res.Status, code: res.StatusCode, retryAfter: retryAfter}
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
			err = c.httpPart(ctx, &out, i+1, len(parts), part, voice)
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

// httpPart synthesizes one part, retrying transient failures (timeouts,
// network errors, HTTP 408/429/5xx) up to three times with backoff. Only
// the failed part is retried, never the whole book. The OpenAI realtime
// path is not retried: it is a hosted service without serverless cold
// starts, and its audio streams in incrementally.
func (c Client) httpPart(ctx context.Context, out *waveOutput, part, total int, text, voice string) error {
	payload, err := json.Marshal(struct {
		Input  string `json:"input"`
		Model  string `json:"model,omitempty"`
		Voice  string `json:"voice,omitempty"`
		Format string `json:"response_format"`
	}{text, c.model, voice, "wav"})
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		err, retry := c.httpPartOnce(ctx, out, payload)
		if err == nil {
			return nil
		}
		if !retry || attempt == maxSpeechAttempts || ctx.Err() != nil {
			if attempt > 1 {
				return fmt.Errorf("after %d attempts: %w", attempt, err)
			}
			return err
		}
		delay := retryDelay(attempt, err)
		if c.OnRetry != nil {
			c.OnRetry(part, total, attempt+1, maxSpeechAttempts, err, delay)
		}
		if err := retrySleep(ctx, delay); err != nil {
			return err
		}
	}
}

// httpPartOnce makes one synthesis attempt and reports whether a failure is
// worth retrying. The part's audio is buffered in memory and appended only
// once fully downloaded, so a failed or retried attempt can never leave a
// partial part in the staged WAV or append the same part twice. One part
// is at most 1800 characters of text, a few minutes of audio.
func (c Client) httpPartOnce(ctx context.Context, out *waveOutput, payload []byte) (error, bool) {
	res, err := c.request(ctx, http.MethodPost, "audio/speech", payload)
	if err != nil {
		return err, retryableRequestError(err)
	}
	defer res.Body.Close()
	audio, err := io.ReadAll(io.LimitReader(res.Body, maxPartAudioBytes+1))
	if err != nil {
		// A dropped connection or timeout mid-download is transient.
		return err, true
	}
	if len(audio) > maxPartAudioBytes {
		return errors.New("speech server returned an unexpectedly large audio part"), false
	}
	// Invalid audio or a format change will not fix itself on a retry.
	return out.appendWAV(bytes.NewReader(audio)), false
}
