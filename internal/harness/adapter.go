package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"atelier/internal/scheduler"
)

type HarnessStatus struct {
	ID         string `json:"id"`
	Installed  bool   `json:"installed"`
	Version    string `json:"version"`
	AuthState  string `json:"auth_state"`
	BinaryPath string `json:"binary_path"`
	Detail     string `json:"detail,omitempty"`
}
type AuthChallenge struct {
	AuthSessionID string `json:"auth_session_id"`
	CallbackPort  int    `json:"callback_port,omitempty"`
	ExpiresAt     int64  `json:"expires_at,omitempty"`
	Mode          string `json:"mode"`
	URL           string `json:"url,omitempty"`
	UserCode      string `json:"user_code,omitempty"`
	Instructions  string `json:"instructions"`
	NeedsInput    bool   `json:"needs_input"`
	Status        string `json:"status"`
}
type TurnRequest struct {
	RunID, WorkDir, Prompt, ResumeSessionID string
	TimeoutSec                              int
	Model, SystemPrompt, PermissionPolicy   string
	UseWorkDir                              bool
}
type PermissionDecision struct {
	Approved bool `json:"approved"`
}
type HarnessAdapter interface {
	ID() string
	Probe(context.Context) (HarnessStatus, error)
	StartAuth(context.Context) (AuthChallenge, error)
	SubmitAuthInput(context.Context, string, string) error
	RunTurn(context.Context, TurnRequest) (<-chan AgentEvent, error)
	RespondPermission(context.Context, string, PermissionDecision) error
	Cancel(context.Context, string) error
}
type SecretLookup func(context.Context, string) (string, error)
type Adapter struct {
	id              string
	slots           *scheduler.Slots
	secret          SecretLookup
	loginOutcome    func(string, string) error
	baseCtx         context.Context
	profile, policy string
	mu              sync.Mutex
	login           *loginProcess
	runs            map[string]context.CancelFunc
	pending         map[string]chan PermissionDecision
}

func New(ctx context.Context, id, profile, policy string, slots *scheduler.Slots, secret SecretLookup, loginOutcome func(string, string) error) (*Adapter, error) {
	if id != "codex" && id != "gemini" && !apiKeyOnly(id) {
		return nil, errors.New("unknown harness")
	}
	if err := os.MkdirAll(filepath.Join(profile, "."+id), 0700); err != nil {
		return nil, err
	}
	a := &Adapter{id: id, slots: slots, secret: secret, loginOutcome: loginOutcome, baseCtx: ctx, profile: profile, policy: policy, runs: make(map[string]context.CancelFunc), pending: make(map[string]chan PermissionDecision)}
	if err := a.installPolicy(); err != nil {
		return nil, err
	}
	return a, nil
}
func (a *Adapter) ID() string { return a.id }

func (a *Adapter) Probe(ctx context.Context) (HarnessStatus, error) {
	status := HarnessStatus{ID: a.id, AuthState: "unknown"}
	binary, err := exec.LookPath(a.id)
	if err != nil {
		return status, nil
	}
	status.Installed = true
	status.BinaryPath = binary
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	release, err := a.slots.Acquire(ctx)
	if err != nil {
		return status, err
	}
	defer release()
	version, err := a.capture(ctx, []string{"--version"}, "", nil)
	if err != nil {
		status.Detail = "无法在 Linux 隔离环境中启动 CLI"
		return status, nil
	}
	status.Version = strings.TrimSpace(version)
	secret, err := a.secret(ctx, a.id)
	if err != nil {
		return status, err
	}
	status.AuthState = "unauthenticated"
	if a.id == "codex" {
		_, err = a.capture(ctx, []string{"login", "status"}, "", nil)
		if err == nil {
			status.AuthState = "authenticated"
			return status, nil
		}
		if secret != "" {
			status.AuthState = "key_configured"
		}
		return status, nil
	}
	if apiKeyOnly(a.id) && secret == "" {
		return status, nil
	}
	if err = a.probeACP(ctx, secret); err == nil {
		status.AuthState = "authenticated"
		if apiKeyOnly(a.id) {
			status.AuthState = "key_configured"
		}
	} else {
		status.Detail = "CLI 未确认可用登录，请检查配置与 API Key"
	}
	return status, nil
}

func (a *Adapter) probeACP(ctx context.Context, secret string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command, err := a.command(acpArgs(a.id, false), "", secret, false, nil)
	if err != nil {
		return err
	}
	process, err := command.Start(ctx, false)
	if err != nil {
		return err
	}
	defer process.Stdout.Close()
	defer func() { cancel(); _ = process.Wait() }()
	return probeACPSession(process)
}

func (a *Adapter) capture(ctx context.Context, args []string, secret string, input *strings.Reader) (string, error) {
	cmd, err := a.command(args, "", secret, false, input)
	if err != nil {
		return "", err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	p, err := cmd.Start(ctx, false)
	if err != nil {
		return "", err
	}
	defer p.Stdout.Close()
	if p.Stdin != nil {
		p.Stdin.Close()
	}
	scanner := JSONLines(p.Stdout)
	var b strings.Builder
	for scanner.Scan() {
		if b.Len()+len(scanner.Bytes()) > 1024 {
			stop()
			_ = p.Wait()
			return "", errors.New("probe output too large")
		}
		b.WriteString(scanner.Text())
		b.WriteByte('\n')
	}
	if err := p.Wait(); err != nil {
		return "", err
	}
	return b.String(), scanner.Err()
}
func (a *Adapter) RunTurn(ctx context.Context, req TurnRequest) (<-chan AgentEvent, error) {
	if req.TimeoutSec <= 0 || req.TimeoutSec > 1800 {
		return nil, errors.New("invalid CLI timeout")
	}
	ctx, stop := context.WithCancel(ctx)
	a.mu.Lock()
	if _, ok := a.runs[req.RunID]; ok {
		a.mu.Unlock()
		stop()
		return nil, errors.New("duplicate run")
	}
	a.runs[req.RunID] = stop
	a.mu.Unlock()
	events := make(chan AgentEvent, 8)
	go func() {
		defer close(events)
		defer stop()
		defer func() { a.mu.Lock(); delete(a.runs, req.RunID); a.mu.Unlock() }()
		emit := func(e AgentEvent) error {
			e.RunID = req.RunID
			select {
			case events <- e:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err := a.turn(ctx, req, emit)
		if err == nil {
			_ = emit(NewEvent(EventCompleted, ""))
			return
		}
		if ctx.Err() == nil {
			text := "CLI 执行失败。请检查安装、登录或隔离配置"
			if errors.Is(err, context.DeadlineExceeded) {
				text = "CLI 执行超时"
			}
			_ = emit(NewEvent(EventError, text))
		}
	}()
	return events, nil
}
func (a *Adapter) turn(ctx context.Context, req TurnRequest, emit func(AgentEvent) error) error {
	release, err := a.slots.Acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	ctx, stop := context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
	defer stop()
	if err := emit(NewEvent(EventInit, "")); err != nil {
		return err
	}
	secret, err := a.secret(ctx, a.id)
	if err != nil {
		return err
	}
	sandboxDir, err := insideWork(req.WorkDir)
	if err != nil {
		return err
	}
	prompt := "本任务工作目录为 " + sandboxDir + "，原始文件在 ../input，交付文件可保存到 ../output。\n\n" + req.Prompt
	var args []string
	var input *strings.Reader
	if a.id == "codex" {
		args = codexArgs(req.ResumeSessionID, sandboxDir)
		if req.Model != "" {
			args = append([]string{"--model", req.Model}, args...)
		}
	} else {
		args = acpArgs(a.id, true)
		if a.id == "gemini" && req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if !req.UseWorkDir {
			prompt = "当前任务包含 input（只读）、work（工作目录）和 output（交付目录）。请使用这些路径。\n\n" + req.Prompt
		}
	}
	if req.SystemPrompt != "" {
		prompt = "角色指令：\n" + req.SystemPrompt + "\n\n" + prompt
	}
	if a.id == "codex" {
		input = strings.NewReader(prompt)
	}
	command, err := a.command(args, req.WorkDir, secret, false, input)
	if err != nil {
		return err
	}
	if req.UseWorkDir {
		for i, arg := range command.Args {
			if arg == "--chdir" {
				command.Args[i+1] = sandboxDir
				break
			}
		}
	}
	if req.PermissionPolicy == "read_only" || req.PermissionPolicy == "strict" {
		for i, arg := range command.Args {
			if arg == "--bind" && i+1 < len(command.Args) && (command.Args[i+1] == req.WorkDir || command.Args[i+1] == filepath.Join(filepath.Dir(req.WorkDir), "output")) {
				command.Args[i] = "--ro-bind"
			}
		}
	}
	procCtx, terminate := context.WithCancel(ctx)
	defer terminate()
	p, err := command.Start(procCtx, false)
	if err != nil {
		return err
	}
	defer p.Stdout.Close()
	if a.id == "codex" {
		err = ParseStream(p.Stdout, a.id, emit)
		if err != nil {
			terminate()
		}
	} else {
		err = a.runACP(ctx, sandboxDir, p, prompt, req, emit)
		if p.Stdin != nil {
			p.Stdin.Close()
		}
		terminate()
	}
	processErr := p.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if a.id == "codex" && processErr != nil {
		return processErr
	}
	return nil
}
func (a *Adapter) Cancel(_ context.Context, id string) error {
	a.mu.Lock()
	stop := a.runs[id]
	a.mu.Unlock()
	if stop == nil {
		return errors.New("run not active")
	}
	stop()
	return nil
}
func (a *Adapter) RespondPermission(ctx context.Context, id string, decision PermissionDecision) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	pending, ok := a.pending[id]
	if !ok {
		return errors.New("permission request not pending")
	}
	select {
	case pending <- decision:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	default:
		return fmt.Errorf("permission already decided")
	}
}
