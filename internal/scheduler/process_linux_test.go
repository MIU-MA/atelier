package scheduler

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCancellationKillsProcessGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	p, err := (Command{Path: "/bin/sh", Args: []string{"-c", `trap '' TERM; (trap '' TERM; while :; do sleep 1; done) & echo $!; wait`}}).Start(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stdout.Close()
	line, err := bufio.NewReader(p.Stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err = fmt.Sscan(line, &pid); err != nil || pid < 2 {
		t.Fatal(line, err)
	}
	start := time.Now()
	cancel()
	if err = p.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if time.Since(start) < GracePeriod-time.Second {
		t.Fatal("TERM grace not applied")
	}
	deadline := time.Now().Add(time.Second)
	for {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if os.IsNotExist(err) || strings.Contains(string(data), ") Z ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child remains running", pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
