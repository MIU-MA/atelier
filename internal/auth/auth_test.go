package auth

import (
	"atelier/internal/audit"
	"atelier/internal/crypto"
	"atelier/internal/store"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestPasswordTOTPLoginAndReplay(t *testing.T) {
	key := make([]byte, 32)
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := crypto.New(key)
	svc, err := New(db, vault, audit.New(db, key), "https://atelier.example.test")
	if err != nil {
		t.Fatal(err)
	}
	setup, err := svc.Provision(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Provision(context.Background()); err == nil {
		t.Fatal("owner duplicated")
	}
	u, _ := url.Parse(setup.TOTPURI)
	code, err := totp.GenerateCode(u.Query().Get("secret"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	svc.Register(mux)
	reqBody, _ := json.Marshal(map[string]string{"password": setup.Password, "totp": code})
	login := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(string(reqBody)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := login()
	if w.Code != 204 {
		t.Fatalf("login %d %s", w.Code, w.Body)
	}
	c := w.Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe session cookie", c)
	}
	if w = login(); w.Code != 401 {
		t.Fatalf("TOTP replay status %d", w.Code)
	}
	request := httptest.NewRequest("POST", "/api/v1/auth/passkey/register/begin", nil)
	request.AddCookie(c)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, request)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"userVerification":"required"`) {
		t.Fatalf("passkey setup %d %s", w.Code, w.Body)
	}
	request = httptest.NewRequest("POST", "/api/v1/auth/logout", nil)
	request.AddCookie(c)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, request)
	if w.Code != 204 || svc.Valid(request) {
		t.Fatal("session not revoked")
	}
}
func TestOnePeerCannotExhaustAnotherPeer(t *testing.T) {
	var guard attemptLimiter
	now := time.Now()
	if !guard.allow(now, "192.0.2.1", 1) || guard.allow(now, "192.0.2.1", 1) || !guard.allow(now, "192.0.2.2", 1) {
		t.Fatal("peer budgets not independent")
	}
}

func TestRateLimitCooldown(t *testing.T) {
	var l limiter
	now := time.Now()
	if !l.allow(now, 1) || l.allow(now, 1) || l.allow(now.Add(30*time.Second), 1) {
		t.Fatal("rate limit not enforced")
	}
	if !l.allow(now.Add(time.Minute), 1) {
		t.Fatal("did not reset")
	}
}
