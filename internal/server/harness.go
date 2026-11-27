package server

import (
	"context"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"atelier/internal/harness"
	"atelier/internal/httpx"
	"atelier/internal/notify"
)

func (s *Server) adapter(w http.ResponseWriter, r *http.Request) *harness.Adapter {
	a := s.adapters[r.PathValue("id")]
	if a == nil {
		httpx.Error(w, 404, "CLI 不存在")
	}
	return a
}
func (s *Server) harnesses(w http.ResponseWriter, r *http.Request) {
	result := make([]harness.HarnessStatus, 0, 2)
	for _, name := range harness.IDs() {
		path, err := exec.LookPath(name)
		status := harness.HarnessStatus{ID: name, Installed: err == nil, BinaryPath: path, AuthState: "unknown"}
		_ = s.db.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE name=?", "auth/"+name).Scan(&status.AuthState)
		result = append(result, status)
	}
	httpx.JSON(w, 200, result)
}
func (s *Server) probe(w http.ResponseWriter, r *http.Request) {
	a := s.adapter(w, r)
	if a == nil {
		return
	}
	if !s.probeMu.TryLock() {
		httpx.Error(w, 429, "已有探活进行中")
		return
	}
	defer s.probeMu.Unlock()
	state, err := a.Probe(r.Context())
	if err != nil {
		httpx.Error(w, 503, "探活未完成，请检查槽位状态")
		return
	}
	ctx := r.Context()
	var old string
	_ = s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name=?", "auth/"+a.ID()).Scan(&old)
	if _, err = s.db.ExecContext(ctx, "INSERT INTO settings(name,value) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", "auth/"+a.ID(), state.AuthState); err != nil {
		httpx.Error(w, 500, "无法保存探活状态")
		return
	}
	if old == "authenticated" && (state.AuthState == "unauthenticated" || state.AuthState == "expired") {
		s.notifier.Enqueue(ctx, notify.Message{Event: notify.AuthExpired, Target: a.ID(), Title: "Atelier 官方 CLI 登录需要检查"})
	}
	httpx.JSON(w, 200, state)
}
func (s *Server) startLogin(w http.ResponseWriter, r *http.Request) {
	a := s.adapter(w, r)
	if a == nil {
		return
	}
	if err := s.log.Append(r.Context(), "owner", "harness.auth_started", a.ID(), httpx.IP(r), nil); err != nil {
		httpx.Error(w, 500, "无法记录登录操作")
		return
	}
	result, err := a.StartAuthMode(r.Context(), r.URL.Query().Get("mode"))
	if err != nil {
		httpx.Error(w, 503, "无法启动登录")
		return
	}
	httpx.JSON(w, 202, result)
}
func (s *Server) loginStatus(w http.ResponseWriter, r *http.Request) {
	a := s.adapter(w, r)
	if a == nil {
		return
	}
	result, err := a.AuthStatus(r.PathValue("session"))
	if err != nil {
		httpx.Error(w, 404, "登录引导已结束")
		return
	}
	httpx.JSON(w, 200, result)
}
func (s *Server) cancelLogin(w http.ResponseWriter, r *http.Request) {
	a := s.adapter(w, r)
	if a == nil {
		return
	}
	if err := s.log.Append(r.Context(), "owner", "harness.auth_cancel", a.ID(), httpx.IP(r), nil); err != nil {
		httpx.Error(w, 500, "无法记录取消操作")
		return
	}
	if err := a.CancelAuth(r.PathValue("session")); err != nil {
		httpx.Error(w, 409, "登录引导已停止")
		return
	}
	w.WriteHeader(204)
}
func (s *Server) submitLogin(w http.ResponseWriter, r *http.Request) {
	a := s.adapter(w, r)
	if a == nil {
		return
	}
	var req struct {
		Session string
		Code    string
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	if err := s.log.Append(r.Context(), "owner", "harness.auth_code_submitted", a.ID(), httpx.IP(r), nil); err != nil {
		httpx.Error(w, 500, "无法记录登录操作")
		return
	}
	if err := a.SubmitAuthInput(r.Context(), req.Session, req.Code); err != nil {
		httpx.Error(w, 400, "授权码无效或登录已过期")
		return
	}
	w.WriteHeader(204)
}
func (s *Server) saveSecret(w http.ResponseWriter, r *http.Request) {
	a := s.adapter(w, r)
	if a == nil {
		return
	}
	var req struct{ Key *string }
	if !httpx.Decode(w, r, &req) {
		return
	}
	if req.Key == nil || len(*req.Key) > 512 || strings.ContainsAny(*req.Key, " \t\n\r\x00") {
		httpx.Error(w, 400, "API Key 格式无效")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		if *req.Key == "" {
			_, err = tx.ExecContext(ctx, "DELETE FROM harnesses WHERE id=?", a.ID())
		} else {
			var encrypted []byte
			encrypted, err = s.vault.Seal("harness/"+a.ID(), []byte(*req.Key))
			if err == nil {
				_, err = tx.ExecContext(ctx, "INSERT INTO harnesses VALUES(?,?) ON CONFLICT(id) DO UPDATE SET encrypted_secrets=excluded.encrypted_secrets", a.ID(), encrypted)
			}
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM settings WHERE name=?", "auth/"+a.ID())
		}
		if err == nil {
			err = s.log.InTx(ctx, tx, "owner", "harness.secret_changed", a.ID(), httpx.IP(r), map[string]any{"configured": *req.Key != ""})
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "无法保存 API Key")
		return
	}
	w.WriteHeader(204)
}

func (s *Server) loginOutcome(provider, status string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if status == "authenticated" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO settings(name,value) VALUES(?,'authenticated') ON CONFLICT(name) DO UPDATE SET value=excluded.value", "auth/"+provider); err != nil {
			return err
		}
	}
	if err = s.log.InTx(ctx, tx, "hub", "harness.auth_finished", provider, "", map[string]any{"status": status}); err != nil {
		return err
	}
	return tx.Commit()
}
