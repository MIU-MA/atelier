package winfs

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRejectProtocolPaths(t *testing.T) {
	for _, path := range []string{
		"../escape", "sub/../escape", "a//b", "/escape", "a/./b", "a/b/", "C:/file", "D:file",
		"\\\\server\\share", "\\\\?\\C:\\file", "\\\\.\\COM1", "//server/share", "a\\b", "file.txt:stream",
		"NUL", "CoN.txt", "PRN ", "AUX", "COM1", "cOm9.txt", "LPT1", "LPT9", "COM¹", "CONOUT$",
		"file.", "file ", "a/.ssh/key", ".atelier-backup/x", ".atelier-trash/x", "f.atelier.part", "a/Startup/x",
	} {
		t.Run(path, func(t *testing.T) {
			if Relative(path) == nil {
				t.Fatal("unsafe path accepted")
			}
		})
	}
	for _, path := range []string{".", "reports/表格.csv", "nulled.txt", "rev..txt"} {
		if err := Relative(path); err != nil {
			t.Errorf("rejected %q: %v", path, err)
		}
	}
}

func TestDangerousRootsAndLinks(t *testing.T) {
	dir := t.TempDir()
	home, _ := os.UserHomeDir()
	for _, target := range []string{filepath.VolumeName(dir) + string(os.PathSeparator), home, filepath.Join(home, "Desktop"), filepath.Join(dir, "Windows"),
		filepath.Join(dir, "Program Files (x86)"), filepath.Join(dir, "Startup"), filepath.Join(dir, ".ssh"),
		"\\\\server\\share", "\\\\?\\C:\\folder", "\\\\.\\C:\\folder"} {
		if bridge, err := Open([]string{target}); err == nil {
			bridge.Close()
			t.Errorf("accepted root %q", target)
		}
	}
	root, outside := filepath.Join(dir, "repo"), filepath.Join(dir, "repository")
	for _, path := range []string{root, outside} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	bridge, err := Open([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	if SameOrBelow(root, outside) {
		t.Fatal("prefix sibling accepted")
	}
	if runtime.GOOS == "windows" {
		if !SameOrBelow(root, strings.ToUpper(filepath.Join(root, "new"))) || SameOrBelow("C:\\repo", "D:\\repo\\file") {
			t.Fatal("Windows case or volume comparison is incorrect")
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "jump")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	for _, path := range []string{"jump", "jump/not-yet-created.txt"} {
		if _, err := bridge.check(0, path, false); err == nil {
			t.Errorf("accepted link %q", path)
		}
	}
}

func TestVerifiedReplaceAndSoftDelete(t *testing.T) {
	dir := t.TempDir()
	bridge, err := Open([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	put := func(data, received, baseline string) error {
		return bridge.Put(0, "project", "file.txt", strings.NewReader(data), int64(len(data)), received, baseline)
	}
	if err := put("old", hash("old"), ""); err != nil {
		t.Fatal(err)
	}
	if err := put("bad", hash("new"), hash("old")); err != ErrDigest {
		t.Fatalf("tampering: %v", err)
	}
	if err := put("new", hash("new"), ""); err != ErrConflict {
		t.Fatalf("overwriting without baseline: %v", err)
	}
	if err := put("new", hash("new"), hash("old")); err != nil {
		t.Fatal(err)
	}
	if err := put("new", hash("new"), hash("old")); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Trash(0, "project", "file.txt", hash("new")); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Trash(0, "project", "file.txt", hash("new")); err != nil {
		t.Fatal(err)
	}
	for kind, value := range map[string]string{".atelier-backup": "old", ".atelier-trash": "new"} {
		paths, _ := filepath.Glob(filepath.Join(dir, "project", kind, "*", "file.txt"))
		if len(paths) != 1 {
			t.Fatalf("%s matched %v", kind, paths)
		}
		if data, err := os.ReadFile(paths[0]); err != nil || string(data) != value {
			t.Fatalf("%s: %q %v", kind, data, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "project", "file.txt")); !os.IsNotExist(err) {
		t.Fatal("file still present")
	}
}
