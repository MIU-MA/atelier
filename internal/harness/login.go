package harness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var ansi = regexp.MustCompile("\\x1b\\[[0-?]*[ -/]*[@-~]")
var urlPattern = regexp.MustCompile(`https://[^[:space:]<>"']+`)
var deviceCode = regexp.MustCompile(`\b[A-Z0-9]{4,6}-[A-Z0-9]{4,6}\b`)
var oauthCode = regexp.MustCompile(`^[a-zA-Z0-9_./-]{16,512}$`)

func randomID() string {
	raw := make([]byte, 16)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

type loginProcess struct {
	finished         chan struct{}
	challenge        AuthChallenge
	stop             context.CancelFunc
	input            io.WriteCloser
	done             bool
	callback         browserChallenge
	callbackAccepted bool
	ctx              context.Context
}

func (a *Adapter) StartAuth(ctx context.Context) (AuthChallenge, error) {
	return a.StartAuthMode(ctx, "")
}

func (a *Adapter) StartAuthMode(ctx context.Context, mode string) (AuthChallenge, error) {
	if apiKeyOnly(a.id) {
		return AuthChallenge{Mode: "api_key", Status: "waiting", Instructions: "请在此 CLI 的 API Key 字段保存凭据，再运行探活"}, nil
	}
	if mode != "" && mode != "loopback_callback" {
		return AuthChallenge{}, errors.New("invalid login mode")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.login != nil && !a.login.done {
		return a.login.challenge, nil
	}
	if err := ctx.Err(); err != nil {
		return AuthChallenge{}, err
	}
	ctx, stop := context.WithTimeout(a.baseCtx, 5*time.Minute)
	pending := &loginProcess{finished: make(chan struct{}), stop: stop, ctx: ctx, challenge: AuthChallenge{AuthSessionID: randomID(), Mode: mode, ExpiresAt: time.Now().Add(5 * time.Minute).Unix(), Status: "starting", Instructions: "正在等待槽位和官方 CLI"}}
	a.login = pending
	go a.runLogin(ctx, pending)
	return pending.challenge, nil
}
func (a *Adapter) AuthStatus(id string) (AuthChallenge, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.login == nil || a.login.challenge.AuthSessionID != id {
		return AuthChallenge{}, errors.New("login session not found")
	}
	return a.login.challenge, nil
}
func (a *Adapter) CancelAuth(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.login == nil || a.login.challenge.AuthSessionID != id || a.login.done {
		return errors.New("login session not active")
	}
	a.login.stop()
	return nil
}
func (a *Adapter) SubmitAuthInput(ctx context.Context, id, input string) error {
	a.mu.Lock()
	pending := a.login
	if pending == nil || pending.challenge.AuthSessionID != id || !pending.challenge.NeedsInput || pending.done {
		a.mu.Unlock()
		return errors.New("authorization code not requested")
	}
	if err := ctx.Err(); err != nil {
		a.mu.Unlock()
		return err
	}
	if pending.ctx.Err() != nil {
		a.mu.Unlock()
		return errors.New("login has expired")
	}
	if pending.challenge.Mode == "loopback_callback" {
		req, err := pending.callback.request(pending.ctx, input)
		if err != nil {
			a.mu.Unlock()
			return err
		}
		pending.challenge.NeedsInput = false
		pending.challenge.Status = "checking"
		a.mu.Unlock()
		if err := replayCallback(req); err != nil {
			a.mu.Lock()
			if !pending.done && pending.ctx.Err() == nil {
				pending.challenge.NeedsInput = true
				pending.challenge.Status = "waiting"
			}
			a.mu.Unlock()
			return err
		}
		a.mu.Lock()
		pending.callbackAccepted = true
		a.mu.Unlock()
		return nil
	}
	if pending.input == nil || !oauthCode.MatchString(input) {
		a.mu.Unlock()
		return errors.New("invalid authorization code")
	}
	pending.challenge.NeedsInput = false
	pending.challenge.Status = "checking"
	writer := pending.input
	a.mu.Unlock()
	_, err := io.WriteString(writer, input+"\n")
	return err
}
func (a *Adapter) runLogin(ctx context.Context, login *loginProcess) {
	defer close(login.finished)
	defer login.stop()
	status := "failed"
	defer func() {
		if status != "authenticated" {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				status = "expired"
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				status = "cancelled"
			}
		}
		if a.loginOutcome != nil {
			if err := a.loginOutcome(a.id, status); err != nil {
				status = "failed"
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		login.challenge.Status = status
		login.challenge.URL = ""
		login.challenge.UserCode = ""
		login.challenge.NeedsInput = false
		login.input = nil
		login.done = true
		if status == "authenticated" {
			login.challenge.Instructions = "官方 CLI 已登录"
		} else {
			login.challenge.Instructions = "登录未完成，请重试或探活检查"
		}
	}()
	release, err := a.slots.Acquire(ctx)
	if err != nil {
		return
	}
	defer release()
	if login.challenge.Mode == "loopback_callback" {
		if a.runLoopback(ctx, login) {
			status = "authenticated"
		}
		return
	}
	if a.id == "gemini" && a.probeACP(ctx, "") == nil {
		status = "authenticated"
		return
	}
	args := []string{"--acp"}
	if a.id == "codex" {
		args = []string{"-c", "cli_auth_credentials_store=\"file\"", "login", "--device-auth"}
	}
	command, err := a.command(args, "", "", true, nil)
	if err != nil {
		return
	}
	procCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := command.Start(procCtx, true)
	if err != nil {
		return
	}
	defer p.Stdout.Close()
	a.mu.Lock()
	login.input = p.Stdin
	a.mu.Unlock()
	buffer := make([]byte, 2048)
	var window, lastURL string
	sentInitialize := false

	for {
		n, readErr := p.Stdout.Read(buffer)
		window += string(buffer[:n])
		if len(window) > 12000 {
			window = window[len(window)-12000:]
		}
		cleaned := ansi.ReplaceAllString(window, "")
		if link, code, need := authOutput(a.id, cleaned); link != "" && link != lastURL {
			a.mu.Lock()
			login.challenge.URL = link
			login.challenge.UserCode = code
			login.challenge.NeedsInput = need
			login.challenge.Status = "waiting"
			login.challenge.Mode = "device_code"
			login.challenge.Instructions = "请在官方页面输入设备码"
			if need {
				login.challenge.Mode = "oauth_url"
				login.challenge.Instructions = "请通过 Google 授权，再粘贴官方页面提供的一次性授权码"
			}
			a.mu.Unlock()
			lastURL = link
		}
		if a.id == "gemini" {
			if !sentInitialize && strings.Contains(window, "\x1b[?1049l") {
				a.mu.Lock()
				checking := login.challenge.Status == "checking"
				a.mu.Unlock()
				if checking {
					sentInitialize = true
					_ = sendLoginInitialize(p.Stdin)
				}
			}
			if strings.Contains(cleaned, `"protocolVersion":1`) && strings.Contains(cleaned, `"id":700007`) && strings.Contains(cleaned, `"result":`) {
				status = "authenticated"
				cancel()
				break
			}
		}
		if readErr != nil {
			break
		}
	}
	if a.id == "codex" {
		if p.Wait() == nil {
			status = "authenticated"
		}
	} else {
		cancel()
		_ = p.Wait()
	}
}
func sendLoginInitialize(w io.Writer) error {
	_, err := io.WriteString(w, `{"jsonrpc":"2.0","id":700007,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`+"\n")
	return err
}

func authOutput(provider, output string) (string, string, bool) {
	matches := urlPattern.FindAllStringIndex(output, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		bounds := matches[i]
		// Require a delimiter so a URL split across PTY reads is never published.
		if bounds[1] == len(output) {
			continue
		}
		raw := output[bounds[0]:bounds[1]]
		if len(raw) > 4096 {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
			continue
		}
		switch provider {
		case "codex":
			if u.Host != "auth.openai.com" || u.Path != "/codex/device" || u.RawQuery != "" {
				continue
			}
			if code := deviceCode.FindString(output[bounds[1]:]); code != "" {
				return raw, code, false
			}
		case "gemini":
			if u.Host != "accounts.google.com" || u.Path != "/o/oauth2/v2/auth" {
				continue
			}
			query := u.Query()
			if query.Get("redirect_uri") != "https://codeassist.google.com/authcode" ||
				query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" ||
				query.Get("code_challenge") == "" || query.Get("state") == "" {
				continue
			}
			for name := range query {
				switch name {
				case "redirect_uri", "response_type", "code_challenge_method", "code_challenge", "state", "scope", "client_id", "access_type", "prompt", "include_granted_scopes":
				default:
					query = nil
				}
				if query == nil {
					break
				}
			}
			if query != nil && strings.Contains(output[bounds[1]:], "Enter the authorization code:") {
				return raw, "", true
			}
		}
	}
	return "", "", false
}

func (a *Adapter) WaitAuth() {
	a.mu.Lock()
	login := a.login
	a.mu.Unlock()
	if login != nil {
		<-login.finished
	}
}
