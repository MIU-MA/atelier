package winfs

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var ErrPath = errors.New("path is outside the allowed Windows file namespace")

type namedRoot struct {
	path  string
	files *os.Root
}

type FS struct{ roots []namedRoot }

func SameOrBelow(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(filepath.VolumeName(root), filepath.VolumeName(target)) {
			return false
		}
		root, target = strings.ToLower(root), strings.ToLower(target)
	}
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func safeName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.TrimRight(name, " .") != name ||
		strings.ContainsAny(name, "\\/:*?\"<>|") {
		return false
	}
	for _, ch := range name {
		if ch < 32 || ch == 127 {
			return false
		}
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "NUL", "PRN", "AUX", "CONIN$", "CONOUT$":
		return false
	}
	if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		strings.Contains("123456789¹²³", base[3:]) && len([]rune(base[3:])) == 1 {
		return false
	}
	return true
}

// Relative validates an untrusted slash-separated protocol path.
func Relative(rel string) error {
	if rel == "." {
		return nil
	}
	if len(rel) > 1024 {
		return ErrPath
	}
	for _, name := range strings.Split(rel, "/") {
		lower := strings.ToLower(name)
		if !safeName(name) || lower == ".atelier-backup" || lower == ".atelier-trash" ||
			lower == ".ssh" || lower == ".git" || lower == "startup" || strings.HasSuffix(lower, ".atelier.part") {
			return ErrPath
		}
	}
	return nil
}

func validAbsolute(path string) bool {
	s := strings.ReplaceAll(path, "\\", "/")
	if strings.HasPrefix(s, "//") || !filepath.IsAbs(path) {
		return false
	}
	volume := filepath.VolumeName(path)
	if runtime.GOOS == "windows" && (len(volume) != 2 || volume[1] != ':') {
		return false
	}
	s = strings.TrimPrefix(s[len(volume):], "/")
	if s == "" {
		return false
	}
	for _, name := range strings.Split(s, "/") {
		if !safeName(name) {
			return false
		}
	}
	return true
}

func dangerous(path string) bool {
	home, _ := os.UserHomeDir()
	if home != "" && SameOrBelow(home, path) && SameOrBelow(path, home) {
		return true
	}
	// Known folders include redirected desktops and Startup folders.
	protected := protectedDirectories()
	if home != "" {
		protected = append(protected, filepath.Join(home, "Desktop"), filepath.Join(home, ".ssh"))
	}
	for _, v := range []string{"SystemRoot", "windir", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
		if dir := os.Getenv(v); dir != "" {
			protected = append(protected, dir)
		}
	}
	for _, dir := range protected {
		if dir != "" && (SameOrBelow(dir, path) || SameOrBelow(path, dir)) {
			return true
		}
	}
	for _, name := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		name = strings.ToLower(name)
		if name == ".ssh" || name == "desktop" || name == "startup" || name == "windows" || strings.HasPrefix(name, "program files") {
			return true
		}
	}
	return false
}

func Open(paths []string) (*FS, error) {
	f := &FS{}
	for _, raw := range paths {
		if !validAbsolute(raw) || dangerous(raw) {
			f.Close()
			return nil, fmt.Errorf("%w: invalid allowed root %q", ErrPath, raw)
		}
		clean := filepath.Clean(raw)
		actual, err := realPath(clean)
		if err != nil || !validAbsolute(actual) || dangerous(actual) ||
			!SameOrBelow(clean, actual) || !SameOrBelow(actual, clean) {
			f.Close()
			return nil, fmt.Errorf("%w: unsafe allowed root %q", ErrPath, raw)
		}
		for _, existing := range f.roots {
			if SameOrBelow(actual, existing.path) || SameOrBelow(existing.path, actual) {
				f.Close()
				return nil, errors.New("allowed roots must not overlap")
			}
		}
		dir, err := os.OpenRoot(actual)
		if err != nil {
			f.Close()
			return nil, err
		}
		f.roots = append(f.roots, namedRoot{path: actual, files: dir})
	}
	return f, nil
}

func (f *FS) Close() {
	for _, root := range f.roots {
		_ = root.files.Close()
	}
}

func (f *FS) containsLocal(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return true
	}
	real, err := resolveParent(abs)
	if err != nil {
		return true
	}
	for _, r := range f.roots {
		if SameOrBelow(r.path, abs) || (err == nil && SameOrBelow(r.path, real)) {
			return true
		}
	}
	return false
}

func (f *FS) Local(path string) (int, string, error) {
	if !validAbsolute(path) {
		return 0, "", ErrPath
	}
	for i, r := range f.roots {
		if SameOrBelow(r.path, path) {
			rel, err := filepath.Rel(r.path, filepath.Clean(path))
			if err == nil {
				rel = filepath.ToSlash(rel)
				_, err = f.check(i, rel, false)
			}
			return i, rel, err
		}
	}
	return 0, "", ErrPath
}

func resolveParent(path string) (string, error) {
	real, err := realPath(path)
	if err == nil {
		return real, nil
	}
	parent := filepath.Dir(path)
	if !os.IsNotExist(err) || parent == path {
		return "", err
	}
	real, err = resolveParent(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, filepath.Base(path)), nil
}

func (f *FS) check(index int, rel string, internal bool) (*os.Root, error) {
	if index < 0 || index >= len(f.roots) || (!internal && Relative(rel) != nil) {
		return nil, ErrPath
	}
	r := f.roots[index]
	local := filepath.FromSlash(rel)
	target := filepath.Clean(filepath.Join(r.path, local))
	real, err := resolveParent(target)
	if err != nil {
		return nil, err
	}
	if !SameOrBelow(r.path, real) || !SameOrBelow(real, target) || !SameOrBelow(target, real) {
		return nil, ErrPath
	}
	// Check each directory entry for links, including dangling links and NTFS junctions.
	prefix := ""
	for _, segment := range strings.Split(local, string(os.PathSeparator)) {
		prefix = filepath.Join(prefix, segment)
		info, err := r.files.Lstat(prefix)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return nil, ErrPath
		}
	}
	return r.files, nil
}

func (f *FS) RootCount() int { return len(f.roots) }

func (f *FS) RootID(index int) string {
	if index < 0 || index >= len(f.roots) {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(f.roots[index].path))))
}

func (f *FS) OpenRead(index int, rel string) (*os.File, error) {
	r, err := f.check(index, rel, false)
	if err != nil {
		return nil, err
	}
	return r.Open(filepath.FromSlash(rel))
}
