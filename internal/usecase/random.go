package usecase

import (
	"crypto/rand"
	"encoding/base64"
)

// randomID returns 16 random bytes as unpadded base64url: 22 characters that
// cannot be guessed, for ids handed to clients.
func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
