package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"atelier/internal/audit"
	"atelier/internal/auth"
	"atelier/internal/crypto"
	"atelier/internal/server"
	"atelier/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: atelier-hub <init|serve|audit-verify> [flags]")
	}
	mode := os.Args[1]
	if mode != "init" && mode != "serve" && mode != "audit-verify" {
		return errors.New("expected init, serve or audit-verify")
	}
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	state := flags.String("state", "./state", "private state directory")
	origin := flags.String("origin", "", "public HTTPS origin, for example https://atelier.example.com")
	listen := flags.String("listen", "127.0.0.1:8787", "loopback listening address")
	tlsCert := flags.String("tls-cert", "", "optional HTTPS certificate for local development")
	tlsKey := flags.String("tls-key", "", "optional HTTPS certificate key")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if err := startupPermissions(); err != nil {
		return err
	}
	abs, err := filepath.Abs(*state)
	if err != nil {
		return err
	}
	if err = prepareState(abs); err != nil {
		return err
	}
	unlock, err := lockState(filepath.Join(abs, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(abs, "master.key")
	if mode == "init" {
		if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			if _, dbErr := os.Lstat(filepath.Join(abs, "atelier.db")); !errors.Is(dbErr, os.ErrNotExist) {
				return errors.New("database exists without its master key")
			}
			if err = crypto.CreateKey(path); err != nil {
				return err
			}
		}
	}
	key, err := crypto.ReadKey(path)
	if err != nil {
		return err
	}
	vault, err := crypto.New(key)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, filepath.Join(abs, "atelier.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	journal := audit.New(db, key)
	clear(key)
	if err = journal.Verify(ctx); err != nil {
		return err
	}
	if mode == "audit-verify" {
		fmt.Println("Audit chain verified")
		return nil
	}
	service, err := auth.New(db, vault, journal, *origin)
	if err != nil {
		return err
	}
	if mode == "init" {
		setup, err := service.Provision(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("Owner: owner\nPassword: %s\nTOTP setup URI: %s\n", setup.Password, setup.TOTPURI)
		return nil
	}
	host, _, err := net.SplitHostPort(*listen)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return errors.New("listen address must be loopback; expose HTTPS through Caddy")
	}
	if (*tlsKey == "") != (*tlsCert == "") {
		return errors.New("configure both TLS files")
	}
	control, err := server.New(ctx, abs, *origin, db, service, vault, journal)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		stop()
		control.Wait()
		return err
	}
	defer listener.Close()
	httpServer := &http.Server{Handler: control.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}}
	result := make(chan error, 1)
	go func() {
		if *tlsCert != "" {
			result <- httpServer.ServeTLS(listener, *tlsCert, *tlsKey)
		} else {
			result <- httpServer.Serve(listener)
		}
	}()
	log.Printf("Atelier Hub listening on %s", listener.Addr())
	select {
	case <-ctx.Done():
	case err = <-result:
		stop()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if shutdownErr := httpServer.Shutdown(shutdown); shutdownErr != nil {
		_ = httpServer.Close()
	}
	control.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func prepareState(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if actual != path {
		return errors.New("state directory must use its resolved path")
	}
	for _, forbidden := range []string{"/usr", "/etc", "/bin", "/lib", "/lib64"} {
		if path == forbidden || strings.HasPrefix(path, forbidden+"/") {
			return errors.New("state must be outside CLI runtime mounts")
		}
	}
	return checkState(path)
}
