package device

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atelier/internal/audit"
	"atelier/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestPairProofAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := New(ctx, db, audit.New(db, make([]byte, 32)))
	m.Handle = func(_ string, _ *Peer) Handler {
		return func(_ context.Context, method string, _ json.RawMessage) (any, error) { return method, nil }
	}
	s := httptest.NewServer(http.HandlerFunc(m.WebSocket))
	defer s.Close()
	url := "ws" + strings.TrimPrefix(s.URL, "http")
	token, _, err := m.Token(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err = db.QueryRow("SELECT token_hash FROM device_pairing_tokens").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(token))
	if string(stored) != string(digest[:]) {
		t.Fatal("token persisted without SHA-256")
	}
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if p, id, err := Dial(ctx, url, key, Pair, "test", token); p != nil || err != nil || id == "" {
		t.Fatalf("pair: %q %v", id, err)
	}
	second, _ := GenerateKey()
	if _, _, err := Dial(ctx, url, second, Pair, "second", token); err == nil {
		t.Fatal("paired with spent token")
	}
	client, id, err := Dial(ctx, url, key, Run, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	go client.Serve(nil)
	var got string
	if err = client.Call(ctx, "test", nil, &got); err != nil || got != "test" {
		t.Fatalf("request: %q %v", got, err)
	}
	if err = m.Revoke(ctx, id, "test"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-client.Done():
	case <-ctx.Done():
		t.Fatal("revocation did not close connection")
	}
	if _, _, err = Dial(ctx, url, key, Run, "", ""); err == nil {
		t.Fatal("revoked key reconnected")
	}
}

func TestUnauthenticatedFramesDiscarded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m := New(ctx, nil, nil)
	called := make(chan struct{}, 1)
	m.Handle = func(string, *Peer) Handler { called <- struct{}{}; return nil }
	s := httptest.NewServer(http.HandlerFunc(m.WebSocket))
	defer s.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(s.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	var c challenge
	if err = wsjson.Read(ctx, conn, &c); err != nil {
		t.Fatal(err)
	}
	if err = wsjson.Write(ctx, conn, frame{ID: 1, Method: "file.write"}); err != nil {
		t.Fatal(err)
	}
	if err = wsjson.Write(ctx, conn, proof{Purpose: "invalid"}); err != nil {
		t.Fatal(err)
	}
	if err = wsjson.Read(ctx, conn, new(accepted)); err == nil {
		t.Fatal("unauthenticated peer admitted")
	}
	select {
	case <-called:
		t.Fatal("unauthenticated input handled")
	default:
	}
}

func TestAgentAuthenticationTimeout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), AuthTimeout+5*time.Second)
	defer cancel()
	manager := New(ctx, nil, nil)
	s := httptest.NewServer(http.HandlerFunc(manager.WebSocket))
	defer s.Close()
	start := time.Now()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(s.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	var challenge challenge
	if err = wsjson.Read(ctx, conn, &challenge); err != nil {
		t.Fatal(err)
	}
	if err = wsjson.Read(ctx, conn, new(accepted)); err == nil {
		t.Fatal("stalled peer obtained authentication")
	}
	elapsed := time.Since(start)
	if ctx.Err() != nil || elapsed < AuthTimeout-time.Second || elapsed > AuthTimeout+3*time.Second {
		t.Fatalf("handshake closed after %s: %v", elapsed, err)
	}
}
