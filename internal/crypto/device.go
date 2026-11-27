package crypto

import "crypto/ed25519"

func deviceMessage(nonce []byte, purpose string) []byte {
	return append([]byte("atelier-device-proof-v1\x00"+purpose+"\x00"), nonce...)
}

func SignDevice(key ed25519.PrivateKey, nonce []byte, purpose string) []byte {
	return ed25519.Sign(key, deviceMessage(nonce, purpose))
}

func VerifyDevice(key ed25519.PublicKey, nonce []byte, purpose string, proof []byte) bool {
	return len(key) == ed25519.PublicKeySize && len(nonce) == 32 && ed25519.Verify(key, deviceMessage(nonce, purpose), proof)
}
