package device

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"atelier/internal/crypto"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func Dial(ctx context.Context, url string, key ed25519.PrivateKey, purpose, name, token string) (*Peer, string, error) {
	handshake, stop := context.WithTimeout(ctx, AuthTimeout)
	defer stop()
	conn, _, err := websocket.Dial(handshake, url, &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return nil, "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.CloseNow()
		}
	}()
	conn.SetReadLimit(4096)
	var c challenge
	if err = wsjson.Read(handshake, conn, &c); err != nil {
		return nil, "", err
	}
	if c.Version != 1 || c.Suite != "" || len(c.Nonce) != 32 {
		return nil, "", errors.New("unsupported device handshake")
	}
	pub := key.Public().(ed25519.PublicKey)
	digest := sha256.Sum256(pub)
	id := hex.EncodeToString(digest[:16])
	p := proof{ID: id, Name: name, Token: token, Purpose: purpose, Signature: crypto.SignDevice(key, c.Nonce, purpose)}
	if purpose == Pair {
		p.PublicKey = pub
	}
	if err = wsjson.Write(handshake, conn, p); err != nil {
		return nil, "", err
	}
	var a accepted
	if err = wsjson.Read(handshake, conn, &a); err != nil {
		return nil, "", err
	}
	if a.ID != id {
		return nil, "", errors.New("unexpected device identity")
	}
	if purpose == Pair {
		return nil, id, nil
	}
	ok = true
	return newPeer(ctx, conn), id, nil
}

func GenerateKey() (ed25519.PrivateKey, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	return key, err
}
