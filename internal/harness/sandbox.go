package harness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"atelier/internal/scheduler"
)

var taskIDPattern = regexp.MustCompile("^[a-f0-9]{32}$")
var sessionIDPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

func insideWork(work string) (string, error) {
	taskID := filepath.Base(filepath.Dir(work))
	if filepath.Base(work) != "work" || !taskIDPattern.MatchString(taskID) {
		return "", errors.New("invalid workspace")
	}
	return "/workspaces/" + taskID + "/work", nil
}

func (a *Adapter) command(args []string, work, secret string, login bool, input *strings.Reader) (scheduler.Command, error) {
	if runtime.GOOS != "linux" {
		return scheduler.Command{}, scheduler.ErrPlatform
	}
	sandbox, err := exec.LookPath("bwrap")
	if err != nil {
		return scheduler.Command{}, err
	}
	binary, err := exec.LookPath(a.id)
	if err != nil {
		return scheduler.Command{}, err
	}
	// CLI installations are administrator-managed under /usr (including /usr/local).
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil || !strings.HasPrefix(resolved, "/usr/") {
		return scheduler.Command{}, errors.New("CLI must be installed under /usr")
	}
	mounts := []string{"--die-with-parent", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-user", "--cap-drop", "ALL",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--ro-bind", "/usr", "/usr", "--dir", "/etc",
		"--bind", a.profile, "/profile", "--ro-bind", a.policy, "/policy"}
	for _, path := range []string{"/bin", "/lib", "/lib64", "/etc/ssl", "/etc/ca-certificates", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/hosts", "/etc/passwd", "/etc/group"} {
		if _, err := os.Stat(path); err == nil {
			mounts = append(mounts, "--ro-bind", path, path)
		}
	}
	cwd := "/tmp"
	if work != "" {
		cwd, err = insideWork(work)
		if err != nil {
			return scheduler.Command{}, err
		}
		hostRoot := filepath.Dir(work)
		mappedRoot := filepath.ToSlash(filepath.Dir(cwd))
		mounts = append(mounts, "--ro-bind", filepath.Join(hostRoot, "input"), mappedRoot+"/input",
			"--bind", work, cwd, "--bind", filepath.Join(hostRoot, "output"), mappedRoot+"/output")
		if a.id != "codex" && a.id != "dsh" {
			cwd = mappedRoot
		}
	}
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/profile", "XDG_CONFIG_HOME=/profile/.config", "XDG_DATA_HOME=/profile/.local/share", "XDG_CACHE_HOME=/profile/.cache", "TMPDIR=/tmp", "LANG=C.UTF-8", "TERM=xterm-256color"}
	env = append(env, providerEnv(a.id, secret)...)
	if a.id == "gemini" {
		name := "gemini-oauth.json"
		if secret != "" {
			name = "gemini-key.json"
			env = append(env, "GEMINI_API_KEY="+secret)
		}
		env = append(env, "GEMINI_CLI_SYSTEM_SETTINGS_PATH=/policy/"+name)
		if login {
			env = append(env, "NO_BROWSER=true", "CI=false")
		} else {
			env = append(env, "NO_BROWSER=true", "CI=true")
		}
	}
	mounts = append(mounts, "--chdir", cwd, "--", binary)
	command := scheduler.Command{Path: sandbox, Args: append(mounts, args...), Env: env}
	if input != nil {
		command.Input = input
	}
	return command, nil
}

func (a *Adapter) installPolicy() error {
	if err := os.MkdirAll(a.policy, 0700); err != nil {
		return err
	}
	if a.id == "opencode" {
		return os.WriteFile(filepath.Join(a.policy, "opencode.json"), []byte(opencodePolicy), 0600)
	}
	if a.id != "gemini" {
		return nil
	}
	for name, auth := range map[string]string{"gemini-oauth.json": "oauth-personal", "gemini-key.json": "gemini-api-key"} {
		body := strings.ReplaceAll(geminiSettings, "AUTH_TYPE", auth)
		if err := os.WriteFile(filepath.Join(a.policy, name), []byte(body), 0600); err != nil {
			return err
		}
	}
	return nil
}

const geminiSettings = `{
 "security":{"auth":{"selectedType":"AUTH_TYPE","enforcedType":"AUTH_TYPE"},"disableYoloMode":true,"disableAlwaysAllow":true,"blockGitExtensions":true,"allowedExtensions":[]},
 "general":{"enableAutoUpdate":false,"enableAutoUpdateNotification":false},
 "advanced":{"ignoreLocalEnv":true},
 "telemetry":{"enabled":false},
 "tools":{"core":["read_file","list_directory","glob","grep_search","write_file","replace"],"allowed":[],"confirmationRequired":["write_file","replace"],"useRipgrep":false},
 "mcp":{"allowed":[]}
}`

func codexArgs(resume, cwd string) []string {
	root := strings.TrimSuffix(cwd, "/work")
	profile := fmt.Sprintf("permissions.atelier={filesystem={%q=%q,%q=%q,%q=%q},network={enabled=false}}", cwd, "write", root+"/input", "read", root+"/output", "write")
	args := []string{"-c", "cli_auth_credentials_store=\"file\"",
		"-c", "approval_policy=\"never\"", "-c", "web_search=\"disabled\"",
		"-c", "default_permissions=\"atelier\"", "-c", profile, "-c", "features.code_mode.enabled=false",
		"--disable", "shell_tool", "--disable", "shell_snapshot", "--disable", "hooks", "--disable", "multi_agent", "--disable", "apps", "--disable", "view_image", "--disable", "goals", "--disable", "code_mode_host",
		"exec"}
	resuming := sessionIDPattern.MatchString(resume)
	if resuming {
		args = append(args, "resume")
	}
	args = append(args, "--strict-config", "--ignore-user-config", "--ignore-rules", "--json", "--skip-git-repo-check")
	if resuming {
		args = append(args, resume)
	}
	return append(args, "-")
}
