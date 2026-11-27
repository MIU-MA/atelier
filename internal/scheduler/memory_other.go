//go:build !linux

package scheduler

func availableMemory() (uint64, error) { return 2 * MinMemory, nil }
