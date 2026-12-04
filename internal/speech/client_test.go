package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCustomSpeechTracksVoicesAndJoinsParts(t *testing.T) {
	var voiceReads int
	var inputs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/proxy/v1/audio/voices":
			voiceReads++
			if voiceReads == 1 {
				io.WriteString(w, `{"voices":["vivian","vivian",""]}`)
			} else {
				io.WriteString(w, `{"voices":["ryan"],"uploaded_voices":[]}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/proxy/v1/audio/speech":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			if request["model"] != "custom-model" || request["voice"] != "ryan" || request["response_format"] != "wav" {
				t.Errorf("unexpected speech request: %v", request)
			}
			inputs = append(inputs, request["input"])
			w.Write(testWAV(byte(len(inputs))))
		default:
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL+"/proxy/v1/audio/speech", "test-key", "custom-model")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"vivian", "ryan"} {
		got, err := client.Voices(context.Background())
		if err != nil || len(got) != 1 || got[0] != want {
			t.Fatalf("Voices() = %v, %v; want %q", got, err, want)
		}
	}

	dest := filepath.Join(t.TempDir(), "book.wav")
	text := strings.Repeat("界", 601)
	var updates int
	err = client.Write(context.Background(), dest, text, "ryan", func(part, total int) {
		updates++
		if part != updates || total != 2 {
			t.Errorf("progress = %d of %d", part, total)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 || updates != 2 || !utf8.ValidString(inputs[0]) || strings.Join(inputs, "") != text {
		t.Fatalf("text was not split losslessly into two UTF-8 requests; got %d requests and %d updates", len(inputs), updates)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 48 || le.Uint32(data[4:]) != 40 || le.Uint32(data[40:]) != 4 ||
		!bytes.Equal(data[44:], []byte{1, 0, 2, 0}) {
		t.Fatalf("invalid combined WAV: %x", data)
	}
}

func TestSpeechFailurePreservesExistingFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "not WAV")
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "book.wav")
	if err := os.WriteFile(dest, []byte("existing audio"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Write(context.Background(), dest, "Talk", "", nil); err == nil {
		t.Fatal("invalid audio was accepted")
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "existing audio" {
		t.Fatalf("existing file changed: %q, %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("temporary output remains: %v, %v", entries, err)
	}
}

func testWAV(sample byte) []byte {
	data := make([]byte, 46)
	copy(data, "RIFF")
	le.PutUint32(data[4:], 38)
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], 16)
	le.PutUint16(data[20:], 1)
	le.PutUint16(data[22:], 1)
	le.PutUint32(data[24:], 24000)
	le.PutUint32(data[28:], 48000)
	le.PutUint16(data[32:], 2)
	le.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	le.PutUint32(data[40:], 2)
	data[44] = sample
	return data
}
