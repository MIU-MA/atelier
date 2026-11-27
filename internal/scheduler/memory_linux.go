package scheduler

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

func availableMemory() (uint64, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 3 && fields[0] == "MemAvailable:" && fields[2] == "kB" {
			kb, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0, err
			}
			return min(kb*1024, cgroupAvailable()), nil
		}
	}
	return 0, errors.New("MemAvailable unavailable")
}

var currentCgroup = sync.OnceValue(func() string {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "0::"); ok && strings.HasPrefix(value, "/") {
			return filepath.Join("/sys/fs/cgroup", filepath.Clean(value))
		}
	}
	return ""
})

func cgroupAvailable() uint64 {
	available := ^uint64(0)
	const root = "/sys/fs/cgroup"
	for dir := currentCgroup(); dir == root || strings.HasPrefix(dir, root+"/"); dir = filepath.Dir(dir) {
		current, err := cgroupNumber(dir, "memory.current")
		if err != nil {
			continue
		}
		for _, name := range []string{"memory.high", "memory.max"} {
			limit, err := cgroupNumber(dir, name)
			if err == nil {
				if limit <= current {
					return 0
				}
				available = min(available, limit-current)
			}
		}
	}
	return available
}
func cgroupNumber(dir, name string) (uint64, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
}
