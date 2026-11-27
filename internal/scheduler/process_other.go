//go:build !linux

package scheduler

import (
	"io"
	"os/exec"
	"time"
)

func launch(*exec.Cmd, io.Reader, bool) (io.WriteCloser, io.ReadCloser, error) {
	return nil, nil, ErrPlatform
}
func reapGroup(int, time.Duration) {}
