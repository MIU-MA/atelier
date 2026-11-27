//go:build !windows

package crypto

import "os"

func privateMode(mode os.FileMode) bool { return mode.Perm() == 0600 }
