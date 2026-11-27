package winfs

import (
	"errors"
	"io"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is read once from the operator's local configuration file.
type Config struct {
	HubURL           string   `yaml:"hub_url"`
	DeviceName       string   `yaml:"device_name"`
	KeyFile          string   `yaml:"key_file"`
	DeliverablesRoot string   `yaml:"deliverables_root"`
	AllowedRoots     []string `yaml:"allowed_roots"`
	DefaultIgnores   []string `yaml:"default_ignores"`
	MaxFileSizeMB    int64    `yaml:"max_file_size_mb"`
}

func Load(filename string) (Config, *FS, error) {
	var cfg Config
	f, err := os.Open(filename)
	if err != nil {
		return cfg, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return cfg, nil, errors.New("agent.yaml exceeds size limit or is unreadable")
	}
	d := yaml.NewDecoder(strings.NewReader(string(data)))
	d.KnownFields(true)
	if err = d.Decode(&cfg); err != nil {
		return cfg, nil, err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return cfg, nil, errors.New("agent.yaml must contain one document")
	}

	u, err := url.Parse(cfg.HubURL)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil || u.Path != "/ws/agent" ||
		u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" {
		return cfg, nil, errors.New("hub_url must be a wss URL ending in /ws/agent")
	}
	if cfg.DeviceName == "" || len(cfg.DeviceName) > 100 || !validAbsolute(cfg.KeyFile) || len(cfg.AllowedRoots) == 0 || len(cfg.AllowedRoots) > 32 {
		return cfg, nil, errors.New("invalid device_name, key_file or allowed_roots")
	}
	if cfg.MaxFileSizeMB == 0 {
		cfg.MaxFileSizeMB = 200
	}
	if cfg.MaxFileSizeMB < 1 || cfg.MaxFileSizeMB > 200 {
		return cfg, nil, errors.New("max_file_size_mb must be between 1 and 200")
	}
	bridge, err := Open(cfg.AllowedRoots)
	if err != nil {
		return cfg, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			bridge.Close()
		}
	}()
	if bridge.containsLocal(filename) || bridge.containsLocal(cfg.KeyFile) || bridge.containsLocal(cfg.KeyFile+".blocks") {
		return cfg, nil, errors.New("agent.yaml and the device key must be outside all allowed roots")
	}
	if cfg.DeliverablesRoot != "" {
		root, rel, err := bridge.Local(cfg.DeliverablesRoot)
		if err != nil || rel == "." {
			return cfg, nil, errors.New("deliverables_root must be a subdirectory of an allowed root")
		}
		if _, err := bridge.check(root, rel, false); err != nil {
			return cfg, nil, err
		}
	}
	ok = true
	return cfg, bridge, nil
}
