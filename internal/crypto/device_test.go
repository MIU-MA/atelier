package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func TestDeviceProofBindsChallengeAndPurpose(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, 32)
	proof := SignDevice(key, nonce, "run")
	if !VerifyDevice(pub, nonce, "run", proof) {
		t.Fatal("valid signature rejected")
	}
	if VerifyDevice(pub, nonce, "pair", proof) {
		t.Fatal("purpose substitution accepted")
	}
	nonce[0] = 1
	if VerifyDevice(pub, nonce, "run", proof) {
		t.Fatal("replayed signature accepted")
	}
	proof[0] ^= 1
	if VerifyDevice(pub, make([]byte, 32), "run", proof) {
		t.Fatal("tampered signature accepted")
	}
}
