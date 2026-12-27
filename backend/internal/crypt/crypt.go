// Package crypt encrypts project secrets and repository tokens with
// AES-256-GCM (spec section 3) and hashes bearer tokens.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
)

// Box seals and opens values with the master key.
type Box struct{ gcm cipher.AEAD }

// New builds a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("the master key must be 32 bytes")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Box{gcm: g}, nil
}

// SecretAAD is the associated data of a project secret.
func SecretAAD(projectID int64, name string) []byte {
	return []byte(fmt.Sprintf("secret:%d:%s", projectID, name))
}

// RepoAAD is the associated data of a repository token.
func RepoAAD(projectID int64, url string) []byte {
	return []byte(fmt.Sprintf("repo:%d:%s", projectID, url))
}

// GitAccountAAD is the associated data of a git account token.
func GitAccountAAD(id int64) []byte {
	return []byte(fmt.Sprintf("gitaccount:%d", id))
}

// ServiceAAD is the associated data of a secret field of a service (revision 9).
func ServiceAAD(serviceID int64, key string) []byte {
	return []byte(fmt.Sprintf("service:%d:%s", serviceID, key))
}

// Seal returns nonce || ciphertext.
func (b *Box) Seal(plain string, aad []byte) []byte {
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return b.gcm.Seal(nonce, nonce, []byte(plain), aad)
}

// Open reverses Seal. It fails if the data or the aad was changed.
func (b *Box) Open(sealed []byte, aad []byte) (string, error) {
	n := b.gcm.NonceSize()
	if len(sealed) < n+b.gcm.Overhead() {
		return "", errors.New("sealed value is too short")
	}
	p, err := b.gcm.Open(nil, sealed[:n], sealed[n:], aad)
	if err != nil {
		return "", errors.New("cannot decrypt: wrong master key or damaged data")
	}
	return string(p), nil
}

// Hash returns the SHA-256 of a token (only hashes are stored).
func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Token returns prefix + 32 random bytes in base64url.
func Token(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}
