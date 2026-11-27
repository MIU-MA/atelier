package main

import (
	"errors"
	"os"
	"syscall"
)

func startupPermissions() error {
	if os.Geteuid() == 0 {
		return errors.New("use a dedicated non-root user for Atelier Hub")
	}
	syscall.Umask(0077)
	return nil
}
func checkState(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("state directory must be owned by the Hub user and have mode 0700")
	}
	return nil
}
func lockState(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("Atelier state is in use")
	}
	return func() { f.Close() }, nil
}
