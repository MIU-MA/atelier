package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"atelier/internal/audit"
	"atelier/internal/crypto"
	"atelier/internal/httpx"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/pquerna/otp/totp"
)

const sessionName = "__Host-atelier-session"
const sessionTTL = 12 * time.Hour

type Service struct {
	db                                               *sql.DB
	vault                                            *crypto.Vault
	log                                              *audit.Log
	passkey                                          *webauthn.WebAuthn
	passwordAttempts, passkeyAttempts, beginAttempts attemptLimiter
	hashing                                          chan struct{}
	mu                                               sync.Mutex
	ceremonies                                       map[string]ceremony
}

type limiter struct {
	mu            sync.Mutex
	start, locked time.Time
	count         int
}

func (l *limiter) allow(now time.Time, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.locked) {
		return false
	}
	if now.Sub(l.start) >= time.Minute {
		l.start = now
		l.count = 0
	}
	if l.count >= max {
		l.locked = now.Add(time.Minute)
		return false
	}
	l.count++
	return true
}

type peerAttempts struct {
	limiter
	seen time.Time
}
type attemptLimiter struct {
	mu    sync.Mutex
	peers map[string]*peerAttempts
	total limiter
}

func (l *attemptLimiter) allow(now time.Time, ip string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.peers == nil {
		l.peers = make(map[string]*peerAttempts)
	}
	p := l.peers[ip]
	if p == nil {
		if len(l.peers) >= 128 {
			for key, value := range l.peers {
				if now.Sub(value.seen) > 2*time.Minute {
					delete(l.peers, key)
				}
			}
			if len(l.peers) >= 128 {
				return false
			}
		}
		p = &peerAttempts{}
		l.peers[ip] = p
	}
	p.seen = now
	return p.allow(now, max) && l.total.allow(now, 8*max)
}

func New(db *sql.DB, v *crypto.Vault, log *audit.Log, origin string) (*Service, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || origin != "https://"+u.Host {
		return nil, errors.New("public origin must be a canonical HTTPS origin with no path")
	}
	wa, err := webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "Atelier", RPOrigins: []string{origin}})
	if err != nil {
		return nil, err
	}
	return &Service{db: db, vault: v, log: log, passkey: wa, hashing: make(chan struct{}, 1), ceremonies: make(map[string]ceremony)}, nil
}

type Bootstrap struct{ Password, TOTPURI string }

func (s *Service) Provision(ctx context.Context) (Bootstrap, error) {
	var setup Bootstrap
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users)").Scan(&exists); err != nil {
		return setup, err
	}
	if exists {
		return setup, errors.New("owner already provisioned")
	}
	generator, err := totp.Generate(totp.GenerateOpts{Issuer: "Atelier", AccountName: "owner", SecretSize: 20})
	if err != nil {
		return setup, err
	}
	secret, err := s.vault.Seal("owner/totp", []byte(generator.Secret()))
	if err != nil {
		return setup, err
	}
	setup = Bootstrap{Password: token(), TOTPURI: generator.URL()}
	passwordHash := hashPassword(setup.Password)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Bootstrap{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO users(id,username,password_hash,totp_secret_enc) VALUES(1,'owner',?,?)", passwordHash, secret); err != nil {
		return Bootstrap{}, err
	}
	if err = s.log.InTx(ctx, tx, "local", "owner.provision", "owner", "", nil); err != nil {
		return Bootstrap{}, err
	}
	if err = tx.Commit(); err != nil {
		return Bootstrap{}, err
	}
	return setup, nil
}

func (s *Service) Register(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/auth/session", s.session)
	m.HandleFunc("POST /api/v1/auth/login", s.login)
	m.Handle("POST /api/v1/auth/logout", s.Require(http.HandlerFunc(s.logout)))
	m.HandleFunc("POST /api/v1/auth/passkey/begin", s.beginLogin)
	m.HandleFunc("POST /api/v1/auth/passkey/finish", s.finishLogin)
	m.Handle("POST /api/v1/auth/passkey/register/begin", s.Require(http.HandlerFunc(s.beginRegistration)))
	m.Handle("POST /api/v1/auth/passkey/register/finish", s.Require(http.HandlerFunc(s.finishRegistration)))
}
func (s *Service) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Valid(r) {
			httpx.Error(w, 401, "请先登录")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func cookieHash(r *http.Request) []byte {
	c, err := r.Cookie(sessionName)
	if err != nil || len(c.Value) != 43 {
		return nil
	}
	sum := sha256.Sum256([]byte(c.Value))
	return sum[:]
}
func (s *Service) Valid(r *http.Request) bool {
	hash := cookieHash(r)
	if hash == nil {
		return false
	}
	var valid bool
	err := s.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM sessions WHERE token_hash=? AND expires_at>unixepoch())", hash).Scan(&valid)
	return err == nil && valid
}
func (s *Service) session(w http.ResponseWriter, r *http.Request) {
	var initialized, hasKey bool
	err := s.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM users),EXISTS(SELECT 1 FROM passkeys)").Scan(&initialized, &hasKey)
	if err != nil {
		httpx.Error(w, 500, "无法读取登录状态")
		return
	}
	httpx.JSON(w, 200, map[string]bool{"authenticated": s.Valid(r), "initialized": initialized, "has_passkey": hasKey})
}
func setCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	age := int(ttl.Seconds())
	if age == 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (s *Service) authenticated(w http.ResponseWriter, r *http.Request, method string, change func(*sql.Tx) error) {
	ctx := r.Context()
	raw := token()
	hashed := sha256.Sum256([]byte(raw))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		httpx.Error(w, 500, "无法创建会话")
		return
	}
	defer tx.Rollback()
	if err = change(tx); err != nil {
		_ = tx.Rollback()
		s.denied(w, r, method)
		return
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=unixepoch() OR token_hash=?", cookieHash(r)); err == nil {
		_, err = tx.ExecContext(ctx, "INSERT INTO sessions VALUES(?,1,?)", hashed[:], time.Now().Add(sessionTTL).Unix())
	}
	if err == nil {
		err = s.log.InTx(ctx, tx, "owner", "auth.login", "owner", httpx.IP(r), map[string]any{"method": method})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		httpx.Error(w, 500, "无法创建会话")
		return
	}
	setCookie(w, sessionName, raw, sessionTTL)
	w.WriteHeader(http.StatusNoContent)
}
func (s *Service) denied(w http.ResponseWriter, r *http.Request, method string) {
	if err := s.log.Append(r.Context(), "anonymous", "auth.failed", "owner", httpx.IP(r), map[string]any{"method": method}); err != nil {
		httpx.Error(w, 500, "无法记录登录结果")
		return
	}
	httpx.Error(w, 401, "认证失败")
}
func throttle(w http.ResponseWriter, r *http.Request, l *attemptLimiter, max int) bool {
	if l.allow(time.Now(), httpx.IP(r), max) {
		return false
	}
	w.Header().Set("Retry-After", "60")
	httpx.Error(w, 429, "尝试次数过多，请稍后再试")
	return true
}

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	const method = "password_totp"
	if throttle(w, r, &s.passwordAttempts, 8) {
		return
	}
	var request struct {
		Password string `json:"password"`
		TOTP     string `json:"totp"`
	}
	if !httpx.Decode(w, r, &request) {
		return
	}
	if len(request.Password) > 256 || len(request.TOTP) != 6 {
		s.denied(w, r, method)
		return
	}
	select {
	case s.hashing <- struct{}{}:
		defer func() { <-s.hashing }()
	default:
		w.Header().Set("Retry-After", "2")
		httpx.Error(w, 429, "请稍后重试")
		return
	}
	var passwordHash, encrypted []byte
	err := s.db.QueryRowContext(r.Context(), "SELECT password_hash,totp_secret_enc FROM users WHERE id=1").Scan(&passwordHash, &encrypted)
	if err != nil || !checkPassword(request.Password, passwordHash) {
		s.denied(w, r, method)
		return
	}
	secret, err := s.vault.Open("owner/totp", encrypted)
	if err != nil {
		httpx.Error(w, 500, "无法验证动态口令")
		return
	}
	step, err := totpStep(string(secret), request.TOTP, time.Now())
	if err != nil {
		s.denied(w, r, method)
		return
	}
	s.authenticated(w, r, method, func(tx *sql.Tx) error {
		updated, err := tx.ExecContext(r.Context(), "UPDATE users SET last_totp_step=? WHERE id=1 AND last_totp_step<?", step, step)
		return oneRow(updated, err)
	})
}
func oneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return fmt.Errorf("expected one updated row")
	}
	return nil
}
func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=?", cookieHash(r))
		if err == nil {
			err = s.log.InTx(ctx, tx, "owner", "auth.logout", "owner", httpx.IP(r), nil)
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "退出失败")
		return
	}
	setCookie(w, sessionName, "", 0)
	w.WriteHeader(http.StatusNoContent)
}
