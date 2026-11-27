package scheduler

import (
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
)

func launch(cmd *exec.Cmd, input io.Reader, terminal bool) (io.WriteCloser, io.ReadCloser, error) {
	if terminal {
		// The PTY creates a session and its own process group via setsid.
		f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 45, Cols: 240})
		if err != nil {
			return nil, nil, err
		}
		return f, f, nil
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return pipeLaunch(cmd, input)
}
func reapGroup(pid int, grace time.Duration) {
	if err := syscall.Kill(-pid, syscall.SIGTERM); errors.Is(err, syscall.ESRCH) {
		return
	}
	timeout := time.Now().Add(grace)
	for time.Now().Before(timeout) {
		if err := syscall.Kill(-pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(35 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
