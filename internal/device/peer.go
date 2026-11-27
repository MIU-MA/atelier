package device

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const AuthTimeout = 10 * time.Second
const FrameLimit = 4 << 20

type challenge struct {
	Version int
	Nonce   []byte
	// Future protocol versions can negotiate a signed X25519/ChaCha20-Poly1305 suite.
	Suite string
}
type proof struct {
	ID, Name, Token, Purpose string
	PublicKey, Signature     []byte
}
type accepted struct{ ID string }

type frame struct {
	ID     uint64
	Method string
	Result bool
	Data   json.RawMessage
	Error  string
}
type Handler func(context.Context, string, json.RawMessage) (any, error)

type Peer struct {
	conn      *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	seq       atomic.Uint64
	roundTrip time.Duration
	mu        sync.Mutex
	pending   map[uint64]chan frame
	requests  chan frame
}

func newPeer(ctx context.Context, c *websocket.Conn) *Peer {
	ctx, cancel := context.WithCancel(ctx)
	return &Peer{conn: c, ctx: ctx, cancel: cancel, pending: make(map[uint64]chan frame), requests: make(chan frame, 2)}
}

func (p *Peer) Close()                { p.cancel(); _ = p.conn.CloseNow() }
func (p *Peer) Done() <-chan struct{} { return p.ctx.Done() }

func (p *Peer) HighLatency() bool { return p.roundTrip >= 1500*time.Millisecond }

func (p *Peer) Call(ctx context.Context, method string, data, out any) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	id := p.seq.Add(1)
	reply := make(chan frame, 1)
	p.mu.Lock()
	if len(p.pending) >= 4 {
		p.mu.Unlock()
		return errors.New("too many device requests")
	}
	p.pending[id] = reply
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, id); p.mu.Unlock() }()
	if err = wsjson.Write(ctx, p.conn, frame{ID: id, Method: method, Data: raw}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return p.ctx.Err()
	case f := <-reply:
		if f.Error != "" {
			return errors.New(f.Error)
		}
		if out != nil {
			return json.Unmarshal(f.Data, out)
		}
		return nil
	}
}

func (p *Peer) Serve(handler Handler) {
	defer p.Close()
	p.conn.SetReadLimit(FrameLimit)
	go p.heartbeat()
	go p.handle(handler)
	for {
		var f frame
		if wsjson.Read(p.ctx, p.conn, &f) != nil {
			return
		}
		if f.ID == 0 {
			continue
		}
		if f.Result {
			p.mu.Lock()
			select {
			case p.pending[f.ID] <- f:
			default:
			}
			p.mu.Unlock()
			continue
		}
		select {
		case p.requests <- f:
		default:
			return
		}
	}
}
func (p *Peer) handle(handler Handler) {
	for {
		select {
		case <-p.ctx.Done():
			return
		case f := <-p.requests:
			reply := frame{ID: f.ID, Result: true}
			if handler == nil {
				reply.Error = "unsupported operation"
			} else {
				value, err := handler(p.ctx, f.Method, f.Data)
				if err == nil {
					reply.Data, err = json.Marshal(value)
				}
				if err != nil {
					reply.Error = err.Error()
				}
			}
			ctx, cancel := context.WithTimeout(p.ctx, 30*time.Second)
			err := wsjson.Write(ctx, p.conn, reply)
			cancel()
			if err != nil {
				p.Close()
				return
			}
		}
	}
}
func (p *Peer) heartbeat() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
			err := p.conn.Ping(ctx)
			cancel()
			if err != nil {
				p.Close()
				return
			}
		}
	}
}
