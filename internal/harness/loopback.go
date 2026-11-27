package harness

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func loopbackURL(raw string) (*url.URL, int, error) {
	if len(raw) > 8192 || !strings.HasPrefix(raw, "http://") {
		return nil, 0, errors.New("invalid callback URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		return nil, 0, errors.New("invalid callback URL")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() {
		return nil, 0, errors.New("invalid callback port")
	}
	return u, port, nil
}

type browserChallenge struct {
	url, path, state string
	port             int
}

func capturedChallenge(provider, raw string) (browserChallenge, error) {
	u, err := url.Parse(raw)
	if (provider != "codex" && provider != "gemini") || err != nil || len(raw) > 8192 || u.Scheme != "https" || u.User != nil || u.Fragment != "" ||
		(provider == "gemini" && u.Host != "accounts.google.com") ||
		(provider == "codex" && u.Host != "auth.openai.com") {
		return browserChallenge{}, errors.New("invalid official authorization URL")
	}
	q := u.Query()
	callback, port, err := loopbackURL(q.Get("redirect_uri"))
	if err != nil || len(q["state"]) != 1 || q.Get("state") == "" || len(q["redirect_uri"]) != 1 || q.Get("response_type") != "code" {
		return browserChallenge{}, errors.New("missing loopback redirect or OAuth state")
	}
	return browserChallenge{url: raw, path: callback.EscapedPath(), state: q.Get("state"), port: port}, nil
}

func (b browserChallenge) request(ctx context.Context, raw string) (*http.Request, error) {
	u, port, err := loopbackURL(raw)
	if err != nil || b.port == 0 || port != b.port || u.EscapedPath() != b.path || len(u.Query()["state"]) != 1 || u.Query().Get("state") != b.state {
		return nil, errors.New("callback does not match the current login")
	}
	u.Host = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	return http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
}

func replayCallback(req *http.Request) error {
	client := http.Client{Timeout: 10 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("CLI callback unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return errors.New("CLI rejected callback")
	}
	return nil
}

const browserCapture = "#!/bin/sh\numask 077\nprintf '%s\\n' \"$1\" > /auth-capture/url.part && mv /auth-capture/url.part /auth-capture/url\n"

func (a *Adapter) runLoopback(ctx context.Context, login *loginProcess) bool {
	dir, err := os.MkdirTemp(a.profile, "auth-capture-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	capture, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer capture.Close()
	if err = os.WriteFile(filepath.Join(dir, "browser"), []byte(browserCapture), 0700); err != nil {
		return false
	}
	args := acpArgs(a.id, false)
	if a.id == "codex" {
		args = []string{"-c", "cli_auth_credentials_store=\"file\"", "login"}
	}
	command, err := a.command(args, "", "", true, nil)
	if err != nil {
		return false
	}
	for i, arg := range command.Args {
		if arg == "--chdir" {
			mounts := append([]string(nil), command.Args[:i]...)
			command.Args = append(append(mounts, "--bind", dir, "/auth-capture"), command.Args[i:]...)
			break
		}
	}
	for i, env := range command.Env {
		if env == "NO_BROWSER=true" {
			command.Env[i] = "NO_BROWSER=false"
		}
	}
	command.Env = append(command.Env, "BROWSER=/auth-capture/browser")
	processCtx, cancel := context.WithCancel(ctx)
	proc, err := command.Start(processCtx, true)
	if err != nil {
		cancel()
		return false
	}
	defer func() { cancel(); proc.Stdout.Close(); _ = proc.Wait() }()
	var outputMu sync.Mutex
	var window string
	go func() {
		buffer := make([]byte, 2048)
		for {
			n, err := proc.Stdout.Read(buffer)
			outputMu.Lock()
			window += string(buffer[:n])
			if len(window) > 16000 {
				window = window[len(window)-16000:]
			}
			outputMu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	published := false
	sentInitialize := false
	for {
		select {
		case <-ctx.Done():
			return false
		case <-proc.Done():
			return a.id == "codex" && proc.Wait() == nil
		case <-ticker.C:
			outputMu.Lock()
			cleaned := ansi.ReplaceAllString(window, "")
			outputMu.Unlock()
			if !published {
				raw, _ := readCapture(capture)
				captured, err := capturedChallenge(a.id, strings.TrimSpace(string(raw)))
				if err != nil {
					captured, err = terminalCapture(a.id, cleaned)
				}
				if err != nil {
					continue
				}
				a.mu.Lock()
				login.callback = captured
				login.challenge.CallbackPort = captured.port
				login.challenge.URL = captured.url
				login.challenge.Status = "waiting"
				login.challenge.NeedsInput = true
				login.challenge.Instructions = "完成官方授权后，粘贴浏览器地址栏中的完整本地回调 URL"
				a.mu.Unlock()
				published = true
			}
			if a.id == "gemini" {
				a.mu.Lock()
				received := login.callbackAccepted
				a.mu.Unlock()
				if received && !sentInitialize {
					if sendLoginInitialize(proc.Stdin) != nil {
						return false
					}
					sentInitialize = true
				}
				if sentInitialize && strings.Contains(cleaned, `"protocolVersion":1`) && strings.Contains(cleaned, `"id":700007`) && strings.Contains(cleaned, `"result":`) {
					return true
				}
			}
		}
	}
}

func readCapture(root *os.Root) ([]byte, error) {
	info, err := root.Lstat("url")
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8193 {
		return nil, errors.New("invalid browser capture")
	}
	file, err := root.Open("url")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, 8194))
}

func terminalCapture(id, output string) (browserChallenge, error) {
	for _, match := range urlPattern.FindAllStringIndex(output, -1) {
		if match[1] == len(output) {
			continue
		}
		if found, err := capturedChallenge(id, output[match[0]:match[1]]); err == nil {
			return found, nil
		}
	}
	return browserChallenge{}, errors.New("authorization URL not captured")
}
