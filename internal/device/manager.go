package device

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"atelier/internal/audit"
	"atelier/internal/crypto"
	"atelier/internal/httpx"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	Pair = "pair"
	Run  = "run"
	Push = "push"
)

type Summary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	OS       string `json:"os"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"last_seen_at"`
	Revoked  *int64 `json:"revoked_at,omitempty"`
}
type attempt struct {
	count int
	until time.Time
}
type Manager struct {
	ctx       context.Context
	db        *sql.DB
	log       *audit.Log
	mu        sync.Mutex
	agents    map[string]*Peer
	peers     map[*Peer]string
	limits    map[string]attempt
	sockets   chan struct{}
	Handle    func(string, *Peer) Handler
	Connected func(string, *Peer)
}

func New(ctx context.Context, db *sql.DB, log *audit.Log) *Manager {
	return &Manager{ctx: ctx, db: db, log: log, agents: make(map[string]*Peer), peers: make(map[*Peer]string), limits: make(map[string]attempt), sockets: make(chan struct{}, 12)}
}
func (m *Manager) Token(ctx context.Context, ip string) (string, int64, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", 0, err
	}
	token := hex.EncodeToString(buf)
	digest := sha256.Sum256([]byte(token))
	expires := time.Now().Add(5 * time.Minute).Unix()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM device_pairing_tokens"); err != nil {
		return "", 0, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO device_pairing_tokens VALUES(?,?)", digest[:], expires); err != nil {
		return "", 0, err
	}
	if err = m.log.InTx(ctx, tx, "owner", "device.token_created", "devices", ip, nil); err != nil {
		return "", 0, err
	}
	if err = tx.Commit(); err != nil {
		return "", 0, err
	}
	return token, expires, nil
}
func (m *Manager) List(ctx context.Context) ([]Summary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows, err := m.db.QueryContext(ctx, "SELECT id,name,os,last_seen_at,revoked_at FROM devices ORDER BY created_at DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Summary, 0)
	for rows.Next() {
		var s Summary
		if err = rows.Scan(&s.ID, &s.Name, &s.OS, &s.LastSeen, &s.Revoked); err != nil {
			return nil, err
		}
		s.Online = m.agents[s.ID] != nil
		result = append(result, s)
	}
	return result, rows.Err()
}
func (m *Manager) Agent(id string) *Peer { m.mu.Lock(); defer m.mu.Unlock(); return m.agents[id] }
func (m *Manager) Revoke(ctx context.Context, id, ip string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE devices SET revoked_at=unixepoch() WHERE id=? AND revoked_at IS NULL", id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("device unavailable")
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status='READY_TO_DELIVER',updated_at=unixepoch() WHERE status='DELIVERING' AND id IN (SELECT task_id FROM file_transfers WHERE device_id=? AND status='PENDING_DEVICE')", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE file_transfers SET status='FAILED',error_msg='device revoked',updated_at=unixepoch() WHERE device_id=? AND status IN ('PENDING_DEVICE','UPLOADING')", id); err != nil {
		return err
	}
	if err = m.log.InTx(ctx, tx, "owner", "device.revoked", id, ip, nil); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	delete(m.agents, id)
	for peer, owner := range m.peers {
		if owner == id {
			peer.Close()
		}
	}
	return nil
}
func (m *Manager) allowPair(ip string) bool {
	now := time.Now()
	for key, a := range m.limits {
		if now.After(a.until) {
			delete(m.limits, key)
		}
	}
	for _, key := range []string{"owner", "ip/" + ip} {
		if m.limits[key].count >= 5 {
			return false
		}
	}
	for _, key := range []string{"owner", "ip/" + ip} {
		a := m.limits[key]
		if a.count == 0 {
			a.until = now.Add(15 * time.Minute)
		}
		a.count++
		m.limits[key] = a
	}
	return true
}
func (m *Manager) authenticate(ctx context.Context, nonce []byte, p proof, ip string) (string, error) {
	denied := errors.New("device authentication failed")
	switch p.Purpose {
	case Pair:
		if !m.allowPair(ip) || len(p.Token) != 64 || p.Name == "" || len(p.Name) > 100 || strings.ContainsAny(p.Name, "\r\n\x00") ||
			!crypto.VerifyDevice(p.PublicKey, nonce, p.Purpose, p.Signature) {
			return "", denied
		}
		digest := sha256.Sum256([]byte(p.Token))
		key := sha256.Sum256(p.PublicKey)
		id := hex.EncodeToString(key[:16])
		tx, err := m.db.BeginTx(ctx, nil)
		if err != nil {
			return "", err
		}
		defer tx.Rollback()
		res, err := tx.ExecContext(ctx, "DELETE FROM device_pairing_tokens WHERE token_hash=? AND expires_at>unixepoch()", digest[:])
		if err != nil {
			return "", err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return "", denied
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO devices(id,name,ed25519_pub_key) VALUES(?,?,?)", id, p.Name, p.PublicKey); err != nil {
			return "", err
		}
		if err = m.log.InTx(ctx, tx, "device", "device.paired", id, ip, nil); err != nil {
			return "", err
		}
		if err = tx.Commit(); err != nil {
			return "", err
		}
		delete(m.limits, "owner")
		delete(m.limits, "ip/"+ip)
		return id, nil
	case Run, Push:
		var key []byte
		if m.db.QueryRowContext(ctx, "SELECT ed25519_pub_key FROM devices WHERE id=? AND revoked_at IS NULL", p.ID).Scan(&key) != nil ||
			!crypto.VerifyDevice(key, nonce, p.Purpose, p.Signature) {
			return "", denied
		}
		return p.ID, nil
	default:
		return "", denied
	}
}
func (m *Manager) WebSocket(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		httpx.Error(w, 403, "设备隧道须由本地客户端连接")
		return
	}
	select {
	case m.sockets <- struct{}{}:
		defer func() { <-m.sockets }()
	default:
		httpx.Error(w, 429, "设备连接数已达上限")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(m.ctx, AuthTimeout)
	defer cancel()
	conn.SetReadLimit(4096)
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return
	}
	started := time.Now()
	if wsjson.Write(ctx, conn, challenge{Version: 1, Nonce: nonce}) != nil {
		return
	}
	var p proof
	for {
		p = proof{}
		if wsjson.Read(ctx, conn, &p) != nil {
			return
		}
		if p.Purpose != "" {
			break
		}
	}
	roundTrip := time.Since(started)
	ip := httpx.IP(r)
	m.mu.Lock()
	id, err := m.authenticate(ctx, nonce, p, ip)
	if err != nil || ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if p.Purpose == Pair {
		m.mu.Unlock()
		_ = wsjson.Write(ctx, conn, accepted{ID: id})
		return
	}
	peer := newPeer(m.ctx, conn)
	peer.roundTrip = roundTrip
	if err = m.seen(ctx, id, "device.connected", ip); err != nil {
		m.mu.Unlock()
		peer.Close()
		return
	}
	if wsjson.Write(ctx, conn, accepted{ID: id}) != nil {
		m.mu.Unlock()
		peer.Close()
		return
	}
	if p.Purpose == Run {
		if current := m.agents[id]; current != nil {
			current.Close()
		}
		m.agents[id] = peer
	}
	m.peers[peer] = id
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.peers, peer)
		if m.agents[id] == peer {
			delete(m.agents, id)
		}
		m.mu.Unlock()
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = m.seen(cleanup, id, "device.disconnected", ip)
	}()
	cancel()
	if p.Purpose == Run && m.Connected != nil {
		go m.Connected(id, peer)
	}
	var handler Handler
	if m.Handle != nil {
		handler = m.Handle(id, peer)
	}
	peer.Serve(handler)
}
func (m *Manager) seen(ctx context.Context, id, event, ip string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE devices SET last_seen_at=unixepoch() WHERE id=?", id); err != nil {
		return err
	}
	if err = m.log.InTx(ctx, tx, "device", event, id, ip, nil); err != nil {
		return err
	}
	return tx.Commit()
}
