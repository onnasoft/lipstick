// Package secrets encrypts the values the server must read back in clear: client keys
// and visitor user secrets. Hashes cannot serve here, because the server needs the
// original key to verify proofs and signatures.
//
// The encryption key lives in a file outside the database, so a copy of the database
// alone does not expose the secrets. Losing the file makes the stored secrets unreadable,
// so it must be backed up with the database.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

// Prefix marks a value that is encrypted. A value without it is clear text, which only
// exists before the migration has encrypted it.
const Prefix = "enc:v1:"

var (
	mu   sync.RWMutex
	aead cipher.AEAD
)

// ErrReservedPrefix is returned when a clear value starts with Prefix, which would make it
// indistinguishable from an encrypted one.
var ErrReservedPrefix = errors.New("secrets: the value starts with a reserved prefix")

// ErrNotLoaded is returned when a value is sealed or opened before the key is loaded.
var ErrNotLoaded = errors.New("secrets: the encryption key is not loaded")

// ErrKeyMissing is returned by Load when the key file does not exist. Nothing is created
// then: the caller decides, see auth.LoadSecretKey.
var ErrKeyMissing = errors.New("secrets: the key file does not exist")

// Load reads the 32-byte key stored as 64 hex characters in path and installs it.
func Load(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrKeyMissing
	}
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return fmt.Errorf("secrets: key file %s is not hex: %w", path, err)
	}
	return SetKey(key)
}

// Create makes a new random key, writes it to path with mode 0600, and installs it. It
// refuses to overwrite an existing file.
func Create(path string) error {
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return SetKey(key)
}

// SetKey installs a 32-byte key. Used by Load and by tests.
func SetKey(key []byte) error {
	if len(key) != 32 {
		return fmt.Errorf("secrets: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	aead = g
	return nil
}

// IsSealed reports whether a stored value is encrypted.
func IsSealed(value string) bool { return strings.HasPrefix(value, Prefix) }

// Seal encrypts plaintext for the column named by label. The label is bound to the
// ciphertext, so a value copied into another column does not decrypt.
func Seal(label, plaintext string) (string, error) {
	// A clear value that starts with the prefix would be taken for a sealed one.
	if IsSealed(plaintext) {
		return "", ErrReservedPrefix
	}
	mu.RLock()
	g := aead
	mu.RUnlock()
	if g == nil {
		return "", ErrNotLoaded
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := g.Seal(nonce, nonce, []byte(plaintext), []byte(label))
	return Prefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open returns the clear text of a stored value. A value without the prefix is returned
// as it is: it is clear text stored before encryption was enabled, and the migration
// encrypts it at startup.
func Open(label, value string) (string, error) {
	if !IsSealed(value) {
		return value, nil
	}
	mu.RLock()
	g := aead
	mu.RUnlock()
	if g == nil {
		return "", ErrNotLoaded
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, Prefix))
	if err != nil {
		return "", fmt.Errorf("secrets: %s is not valid: %w", label, err)
	}
	if len(data) < g.NonceSize() {
		return "", fmt.Errorf("secrets: %s is too short", label)
	}
	nonce, body := data[:g.NonceSize()], data[g.NonceSize():]
	clear, err := g.Open(nil, nonce, body, []byte(label))
	if err != nil {
		return "", fmt.Errorf("secrets: %s cannot be decrypted with this key", label)
	}
	return string(clear), nil
}
