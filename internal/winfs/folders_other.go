//go:build !windows

package winfs

import "path/filepath"

func protectedDirectories() []string { return nil }

func realPath(path string) (string, error) { return filepath.EvalSymlinks(path) }
