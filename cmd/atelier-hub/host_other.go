//go:build !linux && !windows

package main

import "errors"

func startupPermissions() error {
	return errors.New("Atelier Hub runs on Linux; Windows builds support frontend development")
}
func checkState(string) error          { return nil }
func lockState(string) (func(), error) { return nil, startupPermissions() }
