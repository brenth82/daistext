package speech

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stubRetrySleep replaces the backoff wait with a recorder so retry tests
// run instantly, and returns the delays that would have been slept.
func stubRetrySleep(t *testing.T) *[]time.Duration {
	t.Helper()
	var delays []time.Duration
	original := retrySleep
	retrySleep = func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	t.Cleanup(func() { retrySleep = original })
	return &delays
}

func TestSpeechRetriesColdStartErrorsThenSucceeds(t *testing.T) {
	delays := stubRetrySleep(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write(testWAV(7))
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var notices []string
	client.OnRetry = func(part, total, attempt, maxAttempts int, err error, delay time.Duration) {
		notices = append(notices, fmt.Sprintf("part %d of %d attempt %d of %d after %s: %v",
			part, total, attempt, maxAttempts, delay, err))
	}
	dest := filepath.Join(t.TempDir(), "book.wav")
	if err := client.Write(context.Background(), dest, "Talk", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3 (initial plus two retries)", got)
	}
	wantDelays := []time.Duration{2 * time.Second, 5 * time.Second}
	if len(*delays) != len(wantDelays) {
		t.Fatalf("delays = %v, want %v", *delays, wantDelays)
	}
	for i, want := range wantDelays {
		if (*delays)[i] != want {
			t.Fatalf("delays = %v, want %v", *delays, wantDelays)
		}
	}
	if len(notices) != 2 || !strings.Contains(notices[0], "attempt 2 of 4") ||
		!strings.Contains(notices[0], "503") {
		t.Fatalf("retry notices = %v", notices)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 46 || data[44] != 7 {
		t.Fatalf("invalid WAV after retries: %x", data)
	}
}

func TestSpeechDoesNotRetryAuthErrors(t *testing.T) {
	delays := stubRetrySleep(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, "bad-key", "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "book.wav")
	err = client.Write(context.Background(), dest, "Talk", "", nil)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("Write error = %v, want HTTP 401", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want exactly 1 for a 401", got)
	}
	if len(*delays) != 0 {
		t.Fatalf("slept %v before giving up on a 401", *delays)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output file exists after failure: %v", err)
	}
}

func TestSpeechGivesUpAfterThreeRetries(t *testing.T) {
	delays := stubRetrySleep(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "book.wav")
	err = client.Write(context.Background(), dest, "Talk", "", nil)
	if err == nil || !strings.Contains(err.Error(), "after 4 attempts") ||
		!strings.Contains(err.Error(), "502") {
		t.Fatalf("Write error = %v, want 502 after 4 attempts", err)
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("attempts = %d, want 4 (initial plus three retries)", got)
	}
	if len(*delays) != 3 {
		t.Fatalf("delays = %v, want three backoff waits", *delays)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output file exists after failure: %v", err)
	}
}

func TestSpeechHonorsRetryAfter(t *testing.T) {
	delays := stubRetrySleep(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write(testWAV(3))
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "book.wav")
	if err := client.Write(context.Background(), dest, "Talk", "", nil); err != nil {
		t.Fatal(err)
	}
	if len(*delays) != 1 || (*delays)[0] != 30*time.Second {
		t.Fatalf("delays = %v, want one 30s Retry-After wait", *delays)
	}
}

func TestSpeechRetriesTimeouts(t *testing.T) {
	stubRetrySleep(t)
	original := speechHTTP
	speechHTTP = &http.Client{Timeout: 50 * time.Millisecond}
	t.Cleanup(func() { speechHTTP = original })
	var attempts atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		select { // hang until the client times out
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	client, err := NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "book.wav")
	err = client.Write(context.Background(), dest, "Talk", "", nil)
	if err == nil || !strings.Contains(err.Error(), "after 4 attempts") {
		t.Fatalf("Write error = %v, want timeout after 4 attempts", err)
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("attempts = %d, want 4 (initial plus three retries)", got)
	}
}

func TestSpeechRetriesTruncatedAudioWithoutDoubleAppend(t *testing.T) {
	stubRetrySleep(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			// Promise a full WAV, deliver part of it, then drop.
			w.Header().Set("Content-Length", "46")
			w.Write(testWAV(9)[:20])
			return
		}
		w.Write(testWAV(9))
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "book.wav")
	if err := client.Write(context.Background(), dest, "Talk", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	// Exactly one part of audio: the truncated attempt appended nothing.
	if len(data) != 46 || le.Uint32(data[40:]) != 2 || data[44] != 9 {
		t.Fatalf("invalid WAV after truncated retry: %x", data)
	}
}

func TestRetryableRequestError(t *testing.T) {
	for _, tc := range []struct {
		code int
		want bool
	}{
		{400, false}, {401, false}, {403, false}, {404, false},
		{408, true}, {429, true}, {500, true}, {502, true}, {503, true}, {504, true},
	} {
		err := &httpStatusError{path: "audio/speech", code: tc.code}
		if got := retryableRequestError(err); got != tc.want {
			t.Errorf("HTTP %d retryable = %v, want %v", tc.code, got, tc.want)
		}
	}
	if !retryableRequestError(errors.New("connection reset")) {
		t.Error("network error should be retryable")
	}
}
