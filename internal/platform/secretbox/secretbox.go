// Package secretbox encrypts the secrets of companies before they are stored,
// so that a copy of the database does not contain them.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// MinKeyLength is the shortest accepted key.
const MinKeyLength = 32

// Box is safe for concurrent use.
type Box struct{ aead cipher.AEAD }

func New(key string) (*Box, error) {
	if len(key) < MinKeyLength {
		return nil, fmt.Errorf("secretbox: the key must have at least %d characters", MinKeyLength)
	}
	sum := sha256.Sum256([]byte("hajj360/secretbox/v1\x00" + key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plain. The result opens only with the same owner, so a value
// copied to the row of another company is worthless there.
func (b *Box) Seal(plain, owner string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, []byte(plain), []byte(owner)), nil
}

func (b *Box) Open(sealed []byte, owner string) (string, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("secretbox: the value is too short")
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], []byte(owner))
	if err != nil {
		return "", fmt.Errorf("secretbox: %w", err)
	}
	return string(plain), nil
}
