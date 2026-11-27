package winfs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJunctionAndMissingChild(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{project, outside} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Junction creation does not require Windows Developer Mode.
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	command := "New-Item -ErrorAction Stop -ItemType Junction -Path " + q(filepath.Join(project, "jump")) + " -Target " + q(outside) + " | Out-Null"
	if output, err := exec.Command("powershell.exe", "-NoProfile", "-Command", command).CombinedOutput(); err != nil {
		t.Fatalf("junction fixture: %v: %s", err, output)
	}
	f, err := Open([]string{project})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, candidate := range []string{"jump", "JuMp/not-created.txt"} {
		if _, err := f.check(0, candidate, false); err == nil {
			t.Errorf("junction accepted: %s", candidate)
		}
	}
}
