package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brenth82/daistext/internal/settings"
)

func envLookup(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
}

func TestResolveSpeechPrecedence(t *testing.T) {
	saved := settings.SpeechSettings{Endpoint: "http://saved.example/v1", Model: "saved-model"}
	env := map[string]string{
		"DAISTEXT_SPEECH_ENDPOINT": "http://env.example/v1",
		"DAISTEXT_SPEECH_MODEL":    "env-model",
		"DAISTEXT_SPEECH_VOICE":    "env-voice",
		"DAISTEXT_SPEECH_API_KEY":  "env-key",
	}
	tests := []struct {
		name  string
		flags speechFlags
		env   map[string]string
		want  speechConfig
	}{
		{
			name: "saved settings only",
			want: speechConfig{endpoint: "http://saved.example/v1", model: "saved-model"},
		},
		{
			name: "environment beats saved",
			env:  env,
			want: speechConfig{endpoint: "http://env.example/v1", model: "env-model", voice: "env-voice", key: "env-key"},
		},
		{
			name: "flags beat environment",
			flags: speechFlags{
				endpoint: "http://flag.example/v1", endpointSet: true,
				model: "flag-model", modelSet: true,
				voice: "flag-voice", voiceSet: true,
			},
			env:  env,
			want: speechConfig{endpoint: "http://flag.example/v1", model: "flag-model", voice: "flag-voice", key: "env-key"},
		},
		{
			name:  "explicit blank endpoint flag forces OpenAI default",
			flags: speechFlags{endpoint: "", endpointSet: true},
			env:   env,
			want:  speechConfig{endpoint: "", model: "env-model", voice: "env-voice", key: "env-key"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := resolveSpeech(test.flags, envLookup(test.env), saved)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("resolveSpeech = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestResolveSpeechKeySources(t *testing.T) {
	// A saved key is Windows-encrypted. With an environment key present the
	// saved key is never read, so resolution succeeds on any platform.
	saved := settings.SpeechSettings{ProtectedKey: []byte("protected")}
	cfg, err := resolveSpeech(speechFlags{}, envLookup(map[string]string{
		"DAISTEXT_SPEECH_API_KEY": "env-key",
	}), saved)
	if err != nil || cfg.key != "env-key" {
		t.Fatalf("environment key: cfg = %+v, err = %v", cfg, err)
	}
	// An explicitly empty environment key means "no key" and also skips the
	// saved key, for custom servers that allow unauthenticated requests.
	cfg, err = resolveSpeech(speechFlags{}, envLookup(map[string]string{
		"DAISTEXT_SPEECH_API_KEY": "",
	}), saved)
	if err != nil || cfg.key != "" {
		t.Fatalf("empty environment key: cfg = %+v, err = %v", cfg, err)
	}
}

// writeBook creates a minimal DAISY folder whose first article exercises
// speech normalization.
func writeBook(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"book.opf":  `<package><metadata><Title>Test Book</Title><Language>en</Language></metadata><manifest><item id="nav" href="book.ncx"/><item id="s" href="book.smil"/></manifest><spine><itemref idref="s"/></spine></package>`,
		"book.ncx":  `<ncx><navMap><navPoint><navLabel><text>Edition</text></navLabel><content src="book.smil#edition"/><navPoint><navLabel><text>First</text></navLabel><content src="book.smil#one"/></navPoint></navPoint></navMap></ncx>`,
		"book.smil": `<smil><body><seq><par id="edition"><text src="book.xml#e"/></par><par id="one"><text src="book.xml#a"/></par><par><text src="book.xml#p1"/></par></seq></body></smil>`,
		"book.xml":  `<dtbook><book><level1 id="e"><h1>Edition</h1><level2 id="a"><h2>First</h2><p id="p1">Dr. Lee paid $1.50.</p></level2></level1></book></dtbook>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Keep settings.Load away from the real user configuration.
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	return dir
}

func testWAV() []byte {
	data := make([]byte, 46)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], 38)
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 24000)
	binary.LittleEndian.PutUint32(data[28:], 48000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 2)
	data[44] = 1
	return data
}

func TestRunWAVExport(t *testing.T) {
	var request map[string]string
	var authorization string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/speech" {
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Write(testWAV())
	}))
	defer srv.Close()

	book := writeBook(t)
	dest := filepath.Join(t.TempDir(), "book.wav")
	var stdout, stderr bytes.Buffer
	err := run([]string{
		"-input", book, "-sections", "1", "-format", "wav", "-output", dest,
		"-normalize-for-speech", "-voice", "ryan",
	}, envLookup(map[string]string{
		"DAISTEXT_SPEECH_ENDPOINT": srv.URL + "/v1",
		"DAISTEXT_SPEECH_MODEL":    "custom-model",
		"DAISTEXT_SPEECH_API_KEY":  "test-key",
	}), &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "Bearer test-key" {
		t.Errorf("Authorization = %q", authorization)
	}
	if request["model"] != "custom-model" || request["voice"] != "ryan" || request["response_format"] != "wav" {
		t.Errorf("unexpected speech request: %v", request)
	}
	if !strings.Contains(request["input"], "Doctor Lee paid one dollar and fifty cents") {
		t.Errorf("input was not normalized for speech: %q", request["input"])
	}
	if !strings.Contains(stderr.String(), "part 1 of 1") {
		t.Errorf("progress missing from stderr: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Saved "+dest) {
		t.Errorf("stdout = %q", stdout.String())
	}
	data, err := os.ReadFile(dest)
	if err != nil || !bytes.HasPrefix(data, []byte("RIFF")) {
		t.Fatalf("output is not a WAV file: %v", err)
	}
}

func TestRunWAVNeedsKey(t *testing.T) {
	book := writeBook(t)
	dest := filepath.Join(t.TempDir(), "book.wav")
	var stdout, stderr bytes.Buffer
	// No endpoint or key anywhere: blank endpoint means OpenAI, which
	// requires a key.
	err := run([]string{
		"-input", book, "-sections", "1", "-format", "wav", "-output", dest,
	}, envLookup(nil), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "DAISTEXT_SPEECH_API_KEY") {
		t.Fatalf("err = %v, want a message naming DAISTEXT_SPEECH_API_KEY", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("output file exists after configuration failure: %v", err)
	}
}

func TestRunWAVFailureLeavesNoOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "not WAV")
	}))
	defer srv.Close()

	book := writeBook(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "book.wav")
	var stdout, stderr bytes.Buffer
	err := run([]string{
		"-input", book, "-sections", "1", "-format", "wav", "-output", dest,
		"-speech-endpoint", srv.URL + "/v1",
	}, envLookup(nil), &stdout, &stderr)
	if err == nil {
		t.Fatal("invalid audio was accepted")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("output or temporary files remain: %v, %v", entries, err)
	}
}
