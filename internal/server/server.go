package server

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"atelier/internal/audit"
	"atelier/internal/auth"
	"atelier/internal/crypto"
	"atelier/internal/device"
	"atelier/internal/filebridge"
	"atelier/internal/harness"
	"atelier/internal/httpx"
	"atelier/internal/notify"
	"atelier/internal/scheduler"
	"atelier/web"
)

type Server struct {
	db        *sql.DB
	devices   *device.Manager
	bridge    *filebridge.Queue
	auth      *auth.Service
	vault     *crypto.Vault
	log       *audit.Log
	slots     *scheduler.Slots
	notifier  *notify.Center
	tasks     *tasks
	adapters  map[string]*harness.Adapter
	transfers chan struct{}
	sockets   chan struct{}
	tests     chan struct{}
	probeMu   sync.Mutex
	slotsMu   sync.Mutex
	origin    string
}

func New(ctx context.Context, base, origin string, db *sql.DB, authn *auth.Service, v *crypto.Vault, log *audit.Log) (*Server, error) {
	s := &Server{db: db, auth: authn, vault: v, log: log, origin: origin, slots: scheduler.New(), adapters: make(map[string]*harness.Adapter), transfers: make(chan struct{}, 2), sockets: make(chan struct{}, 8), tests: make(chan struct{}, 1)}
	s.devices = device.New(ctx, db, log)
	var limit int
	err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name='slots'").Scan(&limit)
	if err == nil {
		if err = s.slots.Set(limit); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	adapters := make(map[string]harness.HarnessAdapter)
	for _, name := range harness.IDs() {
		a, err := harness.New(ctx, name, filepath.Join(base, "profiles", name), filepath.Join(base, "policy", name), s.slots, s.secret, s.loginOutcome)
		if err != nil {
			return nil, err
		}
		s.adapters[name] = a
		adapters[name] = a
	}
	work := filepath.Join(base, "workspaces")
	if err = os.MkdirAll(work, 0700); err != nil {
		return nil, err
	}
	s.tasks = &tasks{db: db, log: log, base: work, ctx: ctx, adapters: adapters, active: make(map[string]taskRuntime), fileUsers: make(map[string]int)}
	if err = s.tasks.recover(ctx); err != nil {
		return nil, err
	}
	s.notifier = notify.New(ctx, db, v, log, origin)
	s.tasks.notifiers = s.notifier
	cas, err := filebridge.NewCAS(filepath.Join(base, "blocks"))
	if err != nil {
		return nil, err
	}
	s.bridge = &filebridge.Queue{DB: db, Log: log, CAS: cas}
	s.devices.Handle = s.bridgeHandler
	s.devices.Connected = func(id string, peer *device.Peer) { s.bridge.Replay(ctx, id, peer) }
	if err = s.tasks.recoverWorkflows(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Server) Wait() {
	s.tasks.mu.Lock()
	s.tasks.mu.Unlock()
	s.tasks.workers.Wait()
	for _, a := range s.adapters {
		a.WaitAuth()
	}
	s.notifier.Wait()
}
func (s *Server) secret(ctx context.Context, id string) (string, error) {
	var encrypted []byte
	err := s.db.QueryRowContext(ctx, "SELECT encrypted_secrets FROM harnesses WHERE id=?", id).Scan(&encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := s.vault.Open("harness/"+id, encrypted)
	return string(plain), err
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.auth.Register(mux)
	secure := func(pattern string, handler http.HandlerFunc) { mux.Handle(pattern, s.auth.Require(handler)) }
	secure("GET /api/v1/harnesses", s.harnesses)
	secure("POST /api/v1/harnesses/{id}/probe", s.probe)
	secure("POST /api/v1/harnesses/{id}/auth/start", s.startLogin)
	secure("GET /api/v1/harnesses/{id}/auth/{session}", s.loginStatus)
	secure("DELETE /api/v1/harnesses/{id}/auth/{session}", s.cancelLogin)
	secure("POST /api/v1/harnesses/{id}/auth/submit", s.submitLogin)
	secure("PUT /api/v1/harnesses/{id}/secret", s.saveSecret)
	secure("GET /api/v1/system/metrics", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, 200, s.slots.Metrics()) })
	secure("PUT /api/v1/system/slots", s.setSlots)
	secure("GET /api/v1/roles", s.tasks.rolesAPI)
	secure("POST /api/v1/roles", s.tasks.rolesAPI)
	secure("PUT /api/v1/roles", s.tasks.rolesAPI)
	secure("PUT /api/v1/roles/{id}", s.tasks.rolesAPI)
	secure("DELETE /api/v1/roles/{id}", s.tasks.rolesAPI)
	secure("GET /api/v1/workflows", s.tasks.workflowsAPI)
	secure("POST /api/v1/workflows", s.tasks.workflowsAPI)
	secure("PUT /api/v1/workflows", s.tasks.workflowsAPI)
	secure("PUT /api/v1/workflows/{id}", s.tasks.workflowsAPI)
	secure("DELETE /api/v1/workflows/{id}", s.tasks.workflowsAPI)
	secure("GET /api/v1/tasks/{id}/runs", s.tasks.timeline)
	secure("POST /api/v1/tasks/{id}/save-as-workflow", s.tasks.saveWorkflow)
	secure("GET /api/v1/tasks", s.tasks.list)
	secure("POST /api/v1/tasks", s.tasks.create)
	secure("GET /api/v1/tasks/{id}", s.tasks.get)
	secure("POST /api/v1/tasks/{id}/start", s.tasks.start)
	secure("POST /api/v1/tasks/{id}/cancel", s.tasks.cancel)
	secure("GET /api/v1/approvals", s.tasks.approvals)
	secure("POST /api/v1/approvals/{id}/decide", s.tasks.approve)
	secure("GET /api/v1/tasks/{id}/files", s.listFiles)
	secure("POST /api/v1/tasks/{id}/files/upload", s.upload)
	secure("GET /api/v1/tasks/{id}/files/download", s.download)
	secure("GET /api/v1/notifications", s.notifications)
	secure("PUT /api/v1/notifications", s.saveNotification)
	secure("POST /api/v1/notifications/{id}/test", s.testNotification)
	secure("GET /api/v1/audit", func(w http.ResponseWriter, r *http.Request) {
		rows, err := s.log.Recent(r.Context())
		if err != nil {
			httpx.Error(w, 500, "无法读取审计")
			return
		}
		httpx.JSON(w, 200, rows)
	})
	secure("GET /api/v1/devices", s.listDevices)
	secure("GET /api/v1/devices/{id}/browse", s.browseDevice)
	secure("POST /api/v1/tasks/{id}/files/pull-from-device", s.pullDevice)
	secure("GET /api/v1/tasks/{id}/files/diff", s.bridgeDiff)
	secure("POST /api/v1/tasks/{id}/files/deliver", s.deliver)
	secure("POST /api/v1/devices/pairing-token", s.pairingToken)
	secure("POST /api/v1/devices/{id}/revoke", s.revokeDevice)
	mux.HandleFunc("GET /ws/agent", s.devices.WebSocket)
	secure("GET /ws/ui", s.live)
	assets := web.Assets()
	static := http.FileServerFS(assets)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && !strings.HasPrefix(r.URL.Path, "/assets/") {
			switch r.URL.Path {
			case "/manifest.webmanifest", "/sw.js", "/icon-192.png", "/icon-512.png":
			default:
				http.NotFound(w, r)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			if entry, err := fs.Stat(assets, strings.TrimPrefix(r.URL.Path, "/")); err != nil || entry.IsDir() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		static.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self' "+strings.Replace(s.origin, "https://", "wss://", 1)+"; manifest-src 'self'; worker-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if (r.Method != "GET" && r.Method != "HEAD") || r.URL.Path == "/ws/ui" {
			if r.Header.Get("Origin") != s.origin {
				httpx.Error(w, 403, "请求来源无效")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *Server) setSlots(w http.ResponseWriter, r *http.Request) {
	var req struct{ Limit int }
	if !httpx.Decode(w, r, &req) {
		return
	}
	if req.Limit != 1 && req.Limit != 2 {
		httpx.Error(w, 400, "槽位只能设为 1 或 2")
		return
	}
	s.slotsMu.Lock()
	defer s.slotsMu.Unlock()
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "INSERT INTO settings VALUES('slots',?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", strconv.Itoa(req.Limit))
		if err == nil {
			err = s.log.InTx(ctx, tx, "owner", "system.slots", "hub", httpx.IP(r), map[string]any{"limit": req.Limit})
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "无法保存槽位")
		return
	}
	_ = s.slots.Set(req.Limit)
	httpx.JSON(w, 200, s.slots.Metrics())
}
func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	settings, err := s.notifier.List(r.Context())
	if err != nil {
		httpx.Error(w, 500, "无法读取通知配置")
		return
	}
	httpx.JSON(w, 200, settings)
}
func (s *Server) saveNotification(w http.ResponseWriter, r *http.Request) {
	var req notify.Setting
	if !httpx.Decode(w, r, &req) {
		return
	}
	if err := s.notifier.Save(r.Context(), req, httpx.IP(r)); err != nil {
		httpx.Error(w, 400, "无法保存通知配置，请检查地址和筛选项")
		return
	}
	w.WriteHeader(204)
}
func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) {
	select {
	case s.tests <- struct{}{}:
		defer func() { <-s.tests }()
	default:
		httpx.Error(w, 429, "已有测试推送正在发送")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.notifier.Test(ctx, r.PathValue("id")); err != nil {
		httpx.Error(w, 400, "推送失败，请检查渠道配置或网络")
		return
	}
	w.WriteHeader(204)
}
