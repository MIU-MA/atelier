//go:build !windows

package device

func sealSeed(seed []byte) ([]byte, error) { return seed, nil }
func openSeed(seed []byte) ([]byte, error) { return seed, nil }
