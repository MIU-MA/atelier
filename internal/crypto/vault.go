package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type Vault struct{ aead cipher.AEAD }

func New(key []byte) (*Vault, error) {
	if len(key) != 32 {
		return nil, errors.New("master key must contain 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead: aead}, nil
}

func (v *Vault) Seal(scope string, value []byte) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return v.aead.Seal(nonce, nonce, value, []byte(scope)), nil
}

func (v *Vault) Open(scope string, value []byte) ([]byte, error) {
	size := v.aead.NonceSize()
	if len(value) < size+v.aead.Overhead() {
		return nil, errors.New("invalid encrypted value")
	}
	return v.aead.Open(nil, value[:size], value[size:], []byte(scope))
}

func ReadKey(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !privateMode(info.Mode()) {
		return nil, errors.New("master key must be a regular private file (0600)")
	}
	return os.ReadFile(path)
}

// CreateKey publishes a fully written key without replacing an existing key.
func CreateKey(path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".atelier-key-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return err
	}
	if _, err = f.Write(key); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); err != nil {
		return fmt.Errorf("publish master key: %w", err)
	}
	return nil
}
