package winfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalConfigIsStrictAndOutsideReadWriteRoots(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "agent.yaml")
	key := filepath.Join(dir, "private", "device.key")
	settings := fmt.Sprintf("hub_url: wss://atelier.example.com/ws/agent\ndevice_name: Windows\nkey_file: %q\ndeliverables_root: %q\nallowed_roots: [%q]\n", key, filepath.Join(project, "inbox"), project)
	for _, tc := range []struct{ name, body string }{
		{"unknown", settings + "remote_commands: true\n"},
		{"duplicate", settings + "allowed_roots: []\n"},
		{"second_document", settings + "---\nunknown: true\n"},
		{"bad_origin", strings.Replace(settings, "wss://", "ws://", 1)},
		{"shared_key", strings.Replace(settings, fmt.Sprintf("%q", key), fmt.Sprintf("%q", filepath.Join(project, "device.key")), 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(config, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, f, err := Load(config); err == nil {
				f.Close()
				t.Fatal("accepted unsafe local configuration")
			}
		})
	}
	if err := os.WriteFile(config, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, bridge, err := Load(config)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	if bridge.RootCount() != 1 || cfg.MaxFileSizeMB != 200 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}
