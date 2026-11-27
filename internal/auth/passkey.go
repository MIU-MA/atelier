package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"atelier/internal/httpx"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const ceremonyName = "__Host-atelier-ceremony"
const ceremonyTTL = 3 * time.Minute

type owner struct{ keys []webauthn.Credential }

func (o owner) WebAuthnID() []byte                         { return []byte("atelier-owner") }
func (o owner) WebAuthnName() string                       { return "owner" }
func (o owner) WebAuthnDisplayName() string                { return "Atelier" }
func (o owner) WebAuthnCredentials() []webauthn.Credential { return o.keys }

func (s *Service) owner(ctx context.Context) (owner, error) {
	var o owner
	if err := s.db.QueryRowContext(ctx, "SELECT username FROM users WHERE id=1").Scan(new(string)); err != nil {
		return o, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT credential_json FROM passkeys WHERE user_id=1 ORDER BY id")
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var key webauthn.Credential
		if err = rows.Scan(&data); err != nil {
			return o, err
		}
		if err = json.Unmarshal(data, &key); err != nil {
			return o, err
		}
		o.keys = append(o.keys, key)
	}
	return o, rows.Err()
}

type ceremony struct {
	session      webauthn.SessionData
	expiry       time.Time
	registration bool
	boundSession []byte
}

func (s *Service) saveCeremony(w http.ResponseWriter, r *http.Request, data *webauthn.SessionData, registration bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, c := range s.ceremonies {
		if !now.Before(c.expiry) {
			delete(s.ceremonies, k)
		}
	}
	if old, err := r.Cookie(ceremonyName); err == nil {
		delete(s.ceremonies, old.Value)
	}
	id := token()
	var hash []byte
	if registration {
		hash = cookieHash(r)
	}
	s.ceremonies[id] = ceremony{*data, now.Add(ceremonyTTL), registration, hash}
	setCookie(w, ceremonyName, id, ceremonyTTL)
}
func (s *Service) consume(w http.ResponseWriter, r *http.Request, registration bool) (webauthn.SessionData, bool) {
	setCookie(w, ceremonyName, "", 0)
	id, err := r.Cookie(ceremonyName)
	if err != nil {
		return webauthn.SessionData{}, false
	}
	s.mu.Lock()
	c, ok := s.ceremonies[id.Value]
	delete(s.ceremonies, id.Value)
	s.mu.Unlock()
	valid := ok && c.expiry.After(time.Now()) && c.registration == registration
	if registration {
		valid = valid && subtle.ConstantTimeCompare(c.boundSession, cookieHash(r)) == 1
	}
	return c.session, valid
}
func (s *Service) beginLogin(w http.ResponseWriter, r *http.Request) {
	if throttle(w, r, &s.beginAttempts, 12) {
		return
	}
	o, err := s.owner(r.Context())
	if err != nil || len(o.keys) == 0 {
		httpx.Error(w, 400, "请先使用密码和动态口令登录并注册 Passkey")
		return
	}
	options, session, err := s.passkey.BeginLogin(o, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		httpx.Error(w, 500, "无法启动 Passkey 登录")
		return
	}
	s.saveCeremony(w, r, session, false)
	httpx.JSON(w, 200, options.Response)
}
func (s *Service) finishLogin(w http.ResponseWriter, r *http.Request) {
	if throttle(w, r, &s.passkeyAttempts, 8) {
		return
	}
	session, ok := s.consume(w, r, false)
	o, err := s.owner(r.Context())
	if !ok || err != nil {
		s.denied(w, r, "passkey")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	credential, err := s.passkey.FinishLogin(o, session, r)
	if err != nil || credential.Authenticator.CloneWarning {
		s.denied(w, r, "passkey")
		return
	}
	data, err := json.Marshal(credential)
	if err != nil {
		httpx.Error(w, 500, "无法保存 Passkey")
		return
	}
	count := credential.Authenticator.SignCount
	s.authenticated(w, r, "passkey", func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE passkeys SET sign_count=?,credential_json=? WHERE credential_id=? AND (sign_count<? OR (sign_count=0 AND ?=0))", count, data, credential.ID, count, count)
		return oneRow(result, err)
	})
}

func (s *Service) beginRegistration(w http.ResponseWriter, r *http.Request) {
	if throttle(w, r, &s.beginAttempts, 12) {
		return
	}
	o, err := s.owner(r.Context())
	if err != nil || len(o.keys) >= 10 {
		httpx.Error(w, 400, "当前无法注册更多 Passkey")
		return
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(o.keys))
	for _, key := range o.keys {
		exclude = append(exclude, key.Descriptor())
	}
	selection := protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}
	options, session, err := s.passkey.BeginRegistration(o, webauthn.WithAuthenticatorSelection(selection), webauthn.WithExclusions(exclude))
	if err != nil {
		httpx.Error(w, 500, "无法启动 Passkey 注册")
		return
	}
	s.saveCeremony(w, r, session, true)
	httpx.JSON(w, 200, options.Response)
}
func (s *Service) finishRegistration(w http.ResponseWriter, r *http.Request) {
	session, ok := s.consume(w, r, true)
	o, err := s.owner(r.Context())
	if !ok || err != nil {
		httpx.Error(w, 400, "注册请求已过期")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	credential, err := s.passkey.FinishRegistration(o, session, r)
	if err != nil {
		httpx.Error(w, 400, "Passkey 验证失败")
		return
	}
	data, err := json.Marshal(credential)
	if err != nil {
		httpx.Error(w, 500, "无法保存 Passkey")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		result, insertErr := tx.ExecContext(ctx, "INSERT INTO passkeys (user_id,credential_id,public_key,sign_count,name,credential_json) SELECT 1,?,?,?,'Passkey',? WHERE (SELECT count(*) FROM passkeys)<10 AND EXISTS(SELECT 1 FROM sessions WHERE token_hash=? AND expires_at>unixepoch())", credential.ID, credential.PublicKey, credential.Authenticator.SignCount, data, cookieHash(r))
		err = oneRow(result, insertErr)
		if err == nil {
			err = s.log.InTx(ctx, tx, "owner", "auth.passkey_registered", "owner", httpx.IP(r), nil)
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		httpx.Error(w, 400, "无法保存 Passkey")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
