package hash //nolint:revive // intentional name matching domain concept

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"eventsalsa.dev/encryption"
)

// Hasher defines the interface for hashing plaintext strings.
type Hasher interface {
	Hash(plaintext string) string
}

// HMACHasher implements Hasher using HMAC-SHA256.
type HMACHasher struct {
	key []byte
}

// NewHMACHasher returns an HMACHasher initialized with a defensive copy of key.
// It returns an error wrapping encryption.ErrInvalidConfig if key is empty.
func NewHMACHasher(key []byte) (*HMACHasher, error) {
	if len(key) == 0 {
		return nil, fmt.Errorf("hash: key is required: %w", encryption.ErrInvalidConfig)
	}
	return &HMACHasher{key: bytes.Clone(key)}, nil
}

// Hash returns the HMAC-SHA256 hex digest of plaintext.
func (h *HMACHasher) Hash(plaintext string) string {
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(plaintext))
	return hex.EncodeToString(mac.Sum(nil))
}
