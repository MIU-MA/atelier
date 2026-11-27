package harness

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"atelier/internal/scheduler"
)

func TestAdditionalProviderProfilesAndEnvironment(t *testing.T) {
	for _, test := range []struct {
		id       string
		args     []string
		expected string
	}{
		{"dsh", []string{"--profile", "acp"}, "DEEPSEEK_API_KEY"},
		{"opencode", []string{"acp"}, "OPENROUTER_API_KEY"},
	} {
		t.Run(test.id, func(t *testing.T) {
			root := t.TempDir()
			a, err := New(context.Background(), test.id, filepath.Join(root, "profile"), filepath.Join(root, "policy"), scheduler.New(), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if a.ID() != test.id || !reflect.DeepEqual(acpArgs(test.id, true), test.args) {
				t.Fatalf("profile: %v", acpArgs(test.id, true))
			}
			env := providerEnv(test.id, "only-for-this-provider")
			if !slices.Contains(env, test.expected+"=only-for-this-provider") {
				t.Fatal("missing scoped credential")
			}
			for _, v := range env {
				if strings.Contains(v, "_API_KEY=") && !strings.HasPrefix(v, test.expected+"=") {
					t.Fatal("unexpected provider credential")
				}
			}
			challenge, err := a.StartAuth(context.Background())
			if err != nil || challenge.Mode != "api_key" {
				t.Fatalf("auth challenge: %+v %v", challenge, err)
			}
		})
	}
}
