package orchestrator

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = `
id: pipeline
name: Pipeline
max_total_turns: 5
steps:
  - id: build
    role: builder
    prompt_template: 'Run {{.TaskGoal}}. {{.Feedback}}'
    outputs: [".atelier/handoff.md"]
  - id: review
    role: reviewer
    prompt_template: Review
    inputs: [".atelier/handoff.md"]
    outputs: [".atelier/review.json"]
    on_reject: {goto: build, max_retries: 1}
  - id: gate
    type: human_approval
    message: Approve the reviewed changes
`

func TestWorkflowFallbackAndFuse(t *testing.T) {
	spec, err := Parse(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var state State
	if err = state.Next(spec, true, ""); err != nil {
		t.Fatal(err)
	}
	if err = state.Next(spec, false, "regression"); err != nil || state.Cursor != 0 {
		t.Fatalf("fallback: %v %+v", err, state)
	}
	rerun, err := spec.Steps[0].Render("task", state.Feedback)
	if err != nil || !strings.Contains(rerun, "regression") {
		t.Fatalf("feedback: %q %v", rerun, err)
	}
	if err = state.Next(spec, true, ""); err != nil {
		t.Fatal(err)
	}
	if err = state.Next(spec, false, "still broken"); !errors.Is(err, ErrRetries) {
		t.Fatalf("retry fuse: %v", err)
	}
	for i := 0; i < spec.MaxTurns; i++ {
		if err = state.Admit(spec.MaxTurns); err != nil {
			t.Fatal(err)
		}
	}
	if err = state.Admit(spec.MaxTurns); !errors.Is(err, ErrTurns) {
		t.Fatalf("total turn fuse: %v", err)
	}
}

func TestGateSurvivesSerialization(t *testing.T) {
	spec, err := Parse(fixture)
	if err != nil {
		t.Fatal(err)
	}
	old := State{Cursor: 2, Turns: 2, Gate: "gate"}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err = json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if err = restored.Approve(spec, false); err == nil {
		t.Fatal("rejection advanced approval")
	}
	if err = restored.Approve(spec, true); err != nil || restored.Cursor != 3 || restored.Gate != "" {
		t.Fatalf("resume: %+v %v", restored, err)
	}
}

func TestValidateArtifactTransfer(t *testing.T) {
	for _, broken := range []string{
		strings.Replace(fixture, ".atelier/handoff.md", "../escape", 1),
		strings.Replace(fixture, "goto: build", "goto: review", 1),
		strings.Replace(fixture, "name: Pipeline", "name: Pipeline\nunexpected: field", 1),
		fixture + "\n---\nname: additional",
	} {
		if _, err := Parse(broken); err == nil {
			t.Fatal("accepted invalid workflow")
		}
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".atelier"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".atelier", "review.json"), []byte(`{"passed":false,"issues":["revise"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	raw, err := ReadArtifact(root, ".atelier/review.json")
	if err != nil {
		t.Fatal(err)
	}
	passed, feedback, err := Review(raw)
	if err != nil || passed || feedback != "revise" {
		t.Fatalf("review handoff: %q %v %t", feedback, err, passed)
	}
	if _, _, err = Review([]byte(`{"issues":[]}`)); err == nil {
		t.Fatal("accepted missing passed verdict")
	}
}
