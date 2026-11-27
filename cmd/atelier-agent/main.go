package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"atelier/internal/device"
	"atelier/internal/filebridge"
	"atelier/internal/winfs"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("atelier-agent 2")
		return nil
	}
	flags := flag.NewFlagSet("atelier-agent", flag.ContinueOnError)
	config := flags.String("config", "agent.yaml", "path to local agent.yaml")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if len(args) == 1 && args[0] == "version" {
		fmt.Println("atelier-agent 2")
		return nil
	}
	if len(args) == 0 {
		return errors.New("usage: atelier-agent [-config agent.yaml] pair | run | push <dir> --task <id>")
	}
	cfg, files, err := winfs.Load(*config)
	if err != nil {
		return err
	}
	defer files.Close()
	switch args[0] {
	case "pair":
		if len(args) != 1 {
			return errors.New("pair takes the code from stdin")
		}
		fmt.Fprint(os.Stderr, "Atelier pairing code: ")
		code := bufio.NewScanner(os.Stdin)
		if !code.Scan() {
			return errors.New("pairing code is required")
		}
		token := strings.TrimSpace(code.Text())
		if len(token) != 64 {
			return errors.New("invalid pairing code")
		}
		key, err := device.LoadKey(cfg.KeyFile, true)
		if err != nil {
			return err
		}
		_, id, err := device.Dial(ctx, cfg.HubURL, key, device.Pair, cfg.DeviceName, token)
		if err != nil {
			return fmt.Errorf("pairing failed: %w", err)
		}
		fmt.Println("Paired device", id)
		return nil
	case "run", "push":
		key, err := device.LoadKey(cfg.KeyFile, false)
		if err != nil {
			return err
		}
		cas, err := filebridge.NewCAS(cfg.KeyFile + ".blocks")
		if err != nil {
			return err
		}
		agent := &filebridge.Agent{FS: files, CAS: cas, Deliverables: filebridge.Location{Root: -1}, Limit: cfg.MaxFileSizeMB << 20, Ignores: cfg.DefaultIgnores}
		if cfg.DeliverablesRoot != "" {
			index, rel, err := files.Local(cfg.DeliverablesRoot)
			if err != nil {
				return err
			}
			agent.Deliverables = filebridge.Location{Root: index, Path: rel}
		}
		if args[0] == "push" {
			if len(args) != 4 || args[2] != "--task" {
				return errors.New("usage: atelier-agent push <dir> --task <id>")
			}
			abs, err := filepath.Abs(args[1])
			if err != nil {
				return err
			}
			index, rel, err := files.Local(abs)
			if err != nil {
				return err
			}
			peer, _, err := device.Dial(ctx, cfg.HubURL, key, device.Push, "", "")
			if err != nil {
				return err
			}
			defer peer.Close()
			go peer.Serve(nil)
			return agent.Upload(ctx, peer, filebridge.Pull{Task: args[3], Location: filebridge.Location{Root: index, Path: rel}})
		}
		if len(args) != 1 {
			return errors.New("run takes no arguments")
		}
		backoff := time.Second
		for ctx.Err() == nil {
			start := time.Now()
			peer, _, err := device.Dial(ctx, cfg.HubURL, key, device.Run, "", "")
			if err == nil {
				peer.Serve(func(ctx context.Context, method string, data json.RawMessage) (any, error) {
					return agent.Handler(ctx, peer, method, data)
				})
			} else {
				fmt.Fprintln(os.Stderr, "Atelier device connection failed:", err)
			}
			if time.Since(start) > 30*time.Second {
				backoff = time.Second
			}
			wait := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				wait.Stop()
				return ctx.Err()
			case <-wait.C:
			}
			backoff = min(time.Minute, backoff*2)
		}
		return ctx.Err()
	default:
		return errors.New("expected pair, run or push")
	}
}
