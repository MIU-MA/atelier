package scheduler

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

const GracePeriod = 5 * time.Second

var ErrPlatform = errors.New("CLI execution requires Linux")

type Process struct {
	Stdin  io.WriteCloser
	Stdout io.ReadCloser
	done   chan struct{}
	err    error
}

func (p *Process) Wait() error           { <-p.done; return p.err }
func (p *Process) Done() <-chan struct{} { return p.done }

type Command struct {
	Path      string
	Args, Env []string
	Dir       string
	Input     io.Reader
}

func (c Command) Start(ctx context.Context, terminal bool) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	in, out, err := launch(cmd, c.Input, terminal)
	if err != nil {
		return nil, err
	}
	p := &Process{Stdin: in, Stdout: out, done: make(chan struct{})}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	go func() {
		defer close(p.done)
		select {
		case err := <-exited:
			reapGroup(cmd.Process.Pid, GracePeriod)
			p.err = err
		case <-ctx.Done():
			reapGroup(cmd.Process.Pid, GracePeriod)
			<-exited
			p.err = ctx.Err()
			out.Close()
		}
	}()
	return p, nil
}

func pipeLaunch(cmd *exec.Cmd, input io.Reader) (io.WriteCloser, io.ReadCloser, error) {
	cmd.Stderr = nil
	var in io.WriteCloser
	var err error
	if input != nil {
		cmd.Stdin = input
		cmd.WaitDelay = time.Second
	} else {
		in, err = cmd.StdinPipe()
		if err != nil {
			return nil, nil, err
		}
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		if in != nil {
			in.Close()
		}
		return nil, nil, err
	}
	cmd.Stdout = writer
	err = cmd.Start()
	writer.Close()
	if err != nil {
		reader.Close()
		if in != nil {
			in.Close()
		}
		return nil, nil, err
	}
	return in, reader, nil
}
