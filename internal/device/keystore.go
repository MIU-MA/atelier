package device

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"

	"atelier/internal/crypto"
)

func LoadKey(path string, create bool) (ed25519.PrivateKey, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) && create {
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		if err = createDeviceKey(path); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil, errors.New("invalid device key file")
	}
	raw, err := crypto.ReadKey(path)
	if err != nil {
		return nil, err
	}
	seed, err := openSeed(raw)
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid Ed25519 device key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func createDeviceKey(path string) error {
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	protected, err := sealSeed(seed)
	if err != nil {
		return err
	}
	defer clear(protected)
	f, err := os.CreateTemp(filepath.Dir(path), ".atelier-key-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(protected); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}
