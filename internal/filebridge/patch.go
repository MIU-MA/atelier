package filebridge

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"atelier/internal/winfs"
)

const patchLimit = 1 << 20

func patchText(root *os.Root, area, rel string) ([]byte, error) {
	f, err := root.Open(filepath.Join(area, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, patchLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > patchLimit || bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return nil, errors.New("patch requires bounded UTF-8 text")
	}
	return b, nil
}

func patchLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(b), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func MakePatch(workspace string, changes []Change) ([]byte, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out bytes.Buffer
	for _, c := range changes {
		if winfs.Relative(c.Path) != nil || c.Path == "." || strings.ContainsAny(c.Path, "\r\n\t") {
			return nil, winfs.ErrPath
		}
		var from, to []byte
		oldPath, newPath := fmt.Sprintf("%q", "a/"+c.Path), fmt.Sprintf("%q", "b/"+c.Path)
		if c.Before != "" {
			from, err = patchText(root, "input", c.Path)
			if err != nil {
				return nil, err
			}
		} else {
			oldPath = "/dev/null"
		}
		if c.File != nil {
			to, err = patchText(root, "work", c.Path)
			if err != nil {
				return nil, err
			}
		} else {
			newPath = "/dev/null"
		}
		before, after := patchLines(from), patchLines(to)
		if len(before) == 0 && len(after) == 0 {
			continue
		}
		fmt.Fprintf(&out, "--- %s\n+++ %s\n@@ -%d,%d +%d,%d @@\n", oldPath, newPath, min(1, len(before)), len(before), min(1, len(after)), len(after))
		for index, lines := range [][]string{before, after} {
			for _, line := range lines {
				out.WriteByte("-+"[index])
				out.WriteString(line)
				if !strings.HasSuffix(line, "\n") {
					out.WriteString("\n\\ No newline at end of file\n")
				}
			}
		}
		if out.Len() > patchLimit {
			return nil, errors.New("patch exceeds output limit")
		}
	}
	return out.Bytes(), nil
}
