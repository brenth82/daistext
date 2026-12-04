package settings

import (
	"fmt"
	"strings"

	"github.com/brenth82/daistext/internal/dpapi"
)

func (s SpeechSettings) APIKey() (string, error) {
	if len(s.ProtectedKey) == 0 {
		return "", nil
	}
	key, err := dpapi.Protect(s.ProtectedKey, true)
	if err != nil {
		return "", fmt.Errorf("read the saved speech API key: %w", err)
	}
	defer clear(key)
	return string(key), nil
}

func (s *SpeechSettings) SetAPIKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		s.ProtectedKey = nil
		return nil
	}
	raw := []byte(key)
	defer clear(raw)
	protected, err := dpapi.Protect(raw, false)
	if err != nil {
		return fmt.Errorf("protect the speech API key: %w", err)
	}
	s.ProtectedKey = protected
	return nil
}
