package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/brenth82/daistext/internal/daisy"
	"github.com/brenth82/daistext/internal/export"
	"github.com/brenth82/daistext/internal/settings"
	"github.com/brenth82/daistext/internal/speech"
)

func main() {
	if err := run(os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, lookupEnv func(string) (string, bool), stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daistext-cli", flag.ContinueOnError)
	fs.SetOutput(stderr)
	input := fs.String("input", "", "DAISY folder or ZIP")
	out := fs.String("output", "", "destination file")
	format := fs.String("format", "txt", "txt, md, html, pdf, brf, wav (speech)")
	list := fs.Bool("list", false, "list sections with zero-based indices")
	selection := fs.String("sections", "all", "comma-separated indices (output remains in book order)")
	normalizeForSpeech := fs.Bool("normalize-for-speech", false, "normalize English TXT, Markdown, HTML, PDF, and WAV exports for text to speech (defaults to the saved setting)")
	speechEndpoint := fs.String("speech-endpoint", "", "speech API base URL for -format wav, blank for OpenAI (default: DAISTEXT_SPEECH_ENDPOINT, then saved speech settings)")
	speechModel := fs.String("speech-model", "", "speech model for -format wav, blank for the provider default (default: DAISTEXT_SPEECH_MODEL, then saved speech settings)")
	voice := fs.String("voice", "", "voice name for -format wav, blank for the provider default (default: DAISTEXT_SPEECH_VOICE)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	b, err := daisy.Open(*input)
	if err != nil {
		return err
	}
	if *list {
		fmt.Fprintln(stdout, b.Title)
		for i, s := range b.Sections {
			fmt.Fprintf(stdout, "%d\t%s%s\t%d blocks\t%d words\t%.1f min\t%d subtree words\t%.1f subtree min\n",
				i, strings.Repeat("  ", s.Depth), s.Title, len(s.Blocks),
				s.WordCount(), s.ListeningMinutes(),
				b.SubtreeWordCount(i), b.SubtreeListeningMinutes(i))
		}
		return nil
	}
	var ids []int
	if *selection == "all" {
		for i := range b.Sections {
			ids = append(ids, i)
		}
	} else {
		for _, s := range strings.Split(*selection, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil {
				return err
			}
			ids = append(ids, n)
		}
	}
	blocks, err := b.Selected(ids)
	if err != nil {
		return err
	}
	if *out == "" {
		return fmt.Errorf("provide -output")
	}
	s, err := settings.Load()
	if err != nil {
		return err
	}
	if visited["normalize-for-speech"] {
		s.Tools.NormalizeForSpeech = *normalizeForSpeech
	}
	if strings.EqualFold(*format, "wav") {
		cfg, err := resolveSpeech(speechFlags{
			endpoint: *speechEndpoint, endpointSet: visited["speech-endpoint"],
			model: *speechModel, modelSet: visited["speech-model"],
			voice: *voice, voiceSet: visited["voice"],
		}, lookupEnv, s.Speech)
		if err != nil {
			return err
		}
		client, err := speech.NewClient(cfg.endpoint, cfg.key, cfg.model)
		if err != nil {
			return err
		}
		if client.NeedsKey() {
			return fmt.Errorf("speech export needs an API key for OpenAI: set DAISTEXT_SPEECH_API_KEY, save a key in DaisText speech settings, or use a custom server with -speech-endpoint or DAISTEXT_SPEECH_ENDPOINT")
		}
		// Mirror the GUI WAV export: the normalization setting applies,
		// gated on a supported language.
		if s.Tools.NormalizeForSpeech && speech.SupportsLanguage(b.Language) {
			for i := range blocks {
				blocks[i].Text = speech.Normalize(blocks[i].Text)
			}
		}
		client.OnRetry = func(part, total, attempt, maxAttempts int, err error, delay time.Duration) {
			fmt.Fprintf(stderr, "Speech request for part %d of %d failed (%v); retrying in %s (attempt %d of %d)...\n",
				part, total, err, delay, attempt, maxAttempts)
		}
		// Client.Write stages beside the destination and renames on success,
		// so a failed synthesis leaves no partial output behind.
		err = client.Write(context.Background(), *out, export.Text(blocks), cfg.voice,
			func(part, total int) {
				fmt.Fprintf(stderr, "Generating speech, part %d of %d...\n", part, total)
			})
		if err != nil {
			return err
		}
	} else if err := export.Write(context.Background(), *out, *format, b.Title, b.Language, blocks, s.Tools); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Saved", *out)
	return nil
}

type speechFlags struct {
	endpoint, model, voice          string
	endpointSet, modelSet, voiceSet bool
}

type speechConfig struct {
	endpoint, model, voice, key string
}

// resolveSpeech picks each speech setting from, in order: an explicit flag,
// an environment variable, then the settings saved by the app. The API key
// has no flag (it would show in the process list); it comes from
// DAISTEXT_SPEECH_API_KEY or the saved, Windows-encrypted key.
func resolveSpeech(flags speechFlags, lookupEnv func(string) (string, bool), saved settings.SpeechSettings) (speechConfig, error) {
	pick := func(flagValue string, flagSet bool, envName, savedValue string) string {
		if flagSet {
			return flagValue
		}
		if value, ok := lookupEnv(envName); ok {
			return value
		}
		return savedValue
	}
	cfg := speechConfig{
		endpoint: pick(flags.endpoint, flags.endpointSet, "DAISTEXT_SPEECH_ENDPOINT", saved.Endpoint),
		model:    pick(flags.model, flags.modelSet, "DAISTEXT_SPEECH_MODEL", saved.Model),
		voice:    pick(flags.voice, flags.voiceSet, "DAISTEXT_SPEECH_VOICE", ""),
	}
	if key, ok := lookupEnv("DAISTEXT_SPEECH_API_KEY"); ok {
		cfg.key = key
		return cfg, nil
	}
	key, err := saved.APIKey()
	if err != nil {
		return speechConfig{}, fmt.Errorf("%w; set DAISTEXT_SPEECH_API_KEY instead", err)
	}
	cfg.key = key
	return cfg, nil
}
