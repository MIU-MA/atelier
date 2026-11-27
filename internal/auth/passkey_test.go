package auth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"atelier/internal/audit"
	"atelier/internal/crypto"
	"atelier/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func TestPasskeyRegistrationAndSignedAssertion(t *testing.T) {
	const origin = "https://atelier.example.test"
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "passkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key := make([]byte, 32)
	vault, _ := crypto.New(key)
	service, err := New(db, vault, audit.New(db, key), origin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Provision(ctx); err != nil {
		t.Fatal(err)
	}

	// This P-256 private key represents a local test authenticator.
	authenticator, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credentialID := []byte("atelier-test-passkey-id")
	b64 := base64.RawURLEncoding.EncodeToString
	encodedID := b64(credentialID)
	ownerCookie := &http.Cookie{Name: sessionName, Value: token()}
	hashed := sha256.Sum256([]byte(ownerCookie.Value))
	if _, err = db.Exec("INSERT INTO sessions VALUES(?,1,?)", hashed[:], time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	request := func(path string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/v1/auth/passkey"+path, bytes.NewReader(payload))
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	challengeFrom := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var options struct{ Challenge string }
		if w.Code != 200 {
			t.Fatalf("begin: %d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil || options.Challenge == "" {
			t.Fatal("missing challenge", err)
		}
		return options.Challenge
	}
	clientData := func(kind, challenge, site string) []byte {
		data, _ := json.Marshal(map[string]any{"type": "webauthn." + kind, "challenge": challenge, "origin": site, "crossOrigin": false})
		return data
	}
	rp := sha256.Sum256([]byte("atelier.example.test"))
	authData := func(flags byte, count uint32) []byte {
		data := append([]byte(nil), rp[:]...)
		data = append(data, flags)
		return binary.BigEndian.AppendUint32(data, count)
	}
	w := request("/register/begin", nil, ownerCookie)
	challenge := challengeFrom(w)
	ceremony := w.Result().Cookies()[0]
	pub, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: authenticator.X.FillBytes(make([]byte, 32)), -3: authenticator.Y.FillBytes(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	attested := append(authData(0x45, 0), make([]byte, 16)...)
	attested = binary.BigEndian.AppendUint16(attested, uint16(len(credentialID)))
	attested = append(attested, credentialID...)
	attested = append(attested, pub...)
	attestation, err := cbor.Marshal(map[string]any{"fmt": "none", "authData": attested, "attStmt": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	registration := map[string]any{"id": encodedID, "rawId": encodedID, "type": "public-key", "response": map[string]string{
		"attestationObject": b64(attestation), "clientDataJSON": b64(clientData("create", challenge, origin)),
	}}
	w = request("/register/finish", registration, ownerCookie, ceremony)
	if w.Code != 204 {
		t.Fatalf("registration: %d %s", w.Code, w.Body)
	}
	login := func(site string) (map[string]any, *http.Cookie) {
		t.Helper()
		w := request("/begin", nil)
		client := clientData("get", challengeFrom(w), site)
		ceremony := w.Result().Cookies()[0]
		data := authData(0x05, 1)
		digest := sha256.Sum256(client)
		signature, err := ecdsa.SignASN1(rand.Reader, authenticator, sha256Bytes(append(append([]byte(nil), data...), digest[:]...)))
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"id": encodedID, "rawId": encodedID, "type": "public-key", "response": map[string]string{
			"authenticatorData": b64(data), "signature": b64(signature), "clientDataJSON": b64(client),
		}}, ceremony
	}
	assertion, ceremony := login("https://foreign.example.test")
	if w = request("/finish", assertion, ceremony); w.Code != 401 {
		t.Fatal("foreign origin authenticated", w.Code)
	}
	assertion, ceremony = login(origin)
	if w = request("/finish", assertion, ceremony); w.Code != 204 {
		t.Fatalf("assertion: %d %s", w.Code, w.Body)
	}
	if w = request("/finish", assertion, ceremony); w.Code != 401 {
		t.Fatal("challenge replay authenticated", w.Code)
	}
}
func sha256Bytes(value []byte) []byte {
	digest := sha256.Sum256(value)
	return digest[:]
}
