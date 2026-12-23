// Package secret encrypts the secrets that cmsy keeps in the database and must
// read again, such as the client secret of a login provider.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"uuid"
)

const (
	keySize = 32
	// version is the first byte of a sealed value. It changes with the format.
	version = 1
)

// ErrOpen means that a sealed value does not open.
var ErrOpen = errors.New("cannot decrypt the secret: CMSY_SECRET_KEY is wrong, or the stored value changed")

// Box encrypts the secrets of one purpose with AES-256-GCM.
type Box struct {
	aead    cipher.AEAD
	purpose string
}

// New makes a Box. It derives the key of the purpose from the master key, so
// that two purposes never use the same key.
func New(master []byte, purpose string) (*Box, error) {
	if len(master) != keySize {
		return nil, fmt.Errorf("the secret key must have %d bytes", keySize)
	}
	key, err := hkdf.Key(sha256.New, master, nil, "cmsy "+purpose, keySize)
	if err != nil {
		return nil, fmt.Errorf("derive the key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, purpose: purpose}, nil
}

// Seal encrypts a secret of a tenant. The result is the version, the random
// nonce and the encrypted text.
func (b *Box) Seal(tenant uuid.UUID, plaintext []byte) []byte {
	// No nonce: the AEAD makes a random one and puts it before the text.
	sealed := b.aead.Seal(nil, nil, plaintext, b.bind(tenant)) //nolint:gosec // NewGCMWithRandomNonce takes no nonce.
	return append([]byte{version}, sealed...)
}

// Open decrypts a value of Seal. A value of another tenant does not open, so a
// copied row is of no use.
func (b *Box) Open(tenant uuid.UUID, sealed []byte) ([]byte, error) {
	if len(sealed) == 0 || sealed[0] != version {
		return nil, ErrOpen
	}
	plaintext, err := b.aead.Open(nil, nil, sealed[1:], b.bind(tenant))
	if err != nil {
		return nil, ErrOpen
	}
	return plaintext, nil
}

// bind is the additional data: it is not stored, but it must be the same.
func (b *Box) bind(tenant uuid.UUID) []byte {
	data := append([]byte{version}, tenant[:]...)
	return append(data, b.purpose...)
}
