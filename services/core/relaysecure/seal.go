// Package relaysecure defines the versioned, authenticated storage format shared
// by Core and the narrowly patched NanoMDM PostgreSQL adapter. It has no logging.
package relaysecure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"regexp"
)

var ErrKeyring = errors.New("relay storage keyring unavailable or invalid")
var ErrOpen = errors.New("relay encrypted material unavailable")
var versionPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

type Keyring struct {
	active string
	keys   map[string]cipher.AEAD
}
type Sealed struct {
	Version    string `json:"version"`
	Ciphertext []byte `json:"ciphertext"`
}

// Load reads a dedicated secret file; values must never be included in errors.
// Retained versions decrypt old records; only active encrypts new records.
func Load(path string) (*Keyring, error) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 16384 {
		return nil, ErrKeyring
	}
	return Parse(data)
}
func Parse(data []byte) (*Keyring, error) {
	var config struct {
		Active string            `json:"active"`
		Keys   map[string]string `json:"keys"`
	}
	if json.Unmarshal(data, &config) != nil || len(config.Keys) == 0 || len(config.Keys) > 32 {
		return nil, ErrKeyring
	}
	k := &Keyring{active: config.Active, keys: map[string]cipher.AEAD{}}
	for version, encoded := range config.Keys {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(raw) != 32 || !versionPattern.MatchString(version) {
			return nil, ErrKeyring
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, ErrKeyring
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, ErrKeyring
		}
		k.keys[version] = aead
	}
	if k.keys[k.active] == nil {
		return nil, ErrKeyring
	}
	return k, nil
}
func (k *Keyring) Active() string { return k.active }
func (k *Keyring) Seal(plaintext []byte, context string) (Sealed, error) {
	aead := k.keys[k.active]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, ErrOpen
	}
	return Sealed{k.active, aead.Seal(nonce, nonce, plaintext, []byte(context))}, nil
}
func (k *Keyring) Open(s Sealed, context string) ([]byte, error) {
	aead := k.keys[s.Version]
	if aead == nil || len(s.Ciphertext) < aead.NonceSize() {
		return nil, ErrOpen
	}
	raw, err := aead.Open(nil, s.Ciphertext[:aead.NonceSize()], s.Ciphertext[aead.NonceSize():], []byte(context))
	if err != nil {
		return nil, ErrOpen
	}
	return raw, nil
}

func (k *Keyring) HasVersion(version string) bool { return k.keys[version] != nil }
