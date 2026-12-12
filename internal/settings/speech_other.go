//go:build !windows

package settings

import "errors"

// The saved speech API key is encrypted with Windows DPAPI for the account
// that saved it, so it can only be read back on Windows. Elsewhere the CLI
// takes the key from the DAISTEXT_SPEECH_API_KEY environment variable.
func (s SpeechSettings) APIKey() (string, error) {
	if len(s.ProtectedKey) == 0 {
		return "", nil
	}
	return "", errors.New("the saved speech API key is encrypted for Windows and cannot be read on this system")
}

func (s *SpeechSettings) SetAPIKey(string) error {
	return errors.New("saving a speech API key requires Windows")
}
