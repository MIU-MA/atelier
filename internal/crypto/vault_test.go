package crypto

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := CreateKey(path); err != nil {
		t.Fatal(err)
	}
	if err := CreateKey(path); err == nil {
		t.Fatal("key replaced")
	}
	key, err := ReadKey(path)
	if err != nil {
		t.Fatal(err)
	}
	vault, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	a, err := vault.Seal("one", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := vault.Seal("one", []byte("secret"))
	if err != nil || bytes.Equal(a, b) {
		t.Fatal("nonce reused", err)
	}
	if plain, err := vault.Open("one", b); err != nil || string(plain) != "secret" {
		t.Fatal("round trip", err)
	}
	if _, err := vault.Open("two", b); err == nil {
		t.Fatal("scope substitution succeeded")
	}
	b[len(b)-1] ^= 1
	if _, err := vault.Open("one", b); err == nil {
		t.Fatal("modified ciphertext accepted")
	}
}
