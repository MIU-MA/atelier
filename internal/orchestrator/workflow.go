package orchestrator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"text/template"

	"atelier/internal/winfs"
	"gopkg.in/yaml.v3"
)

const PlannerID = "atelier-planner"
const SupervisorID = "atelier-supervisor"
const PlanPath = ".atelier/plan.json"
const DecisionPath = ".atelier/decision.json"
const MaxDocument = 64 << 10

var identifier = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")

type Role struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Harness      string `json:"harness_id"`
	Model        string `json:"model"`
	SystemPrompt string `json:"system_prompt"`
	Permission   string `json:"permission_policy"`
	Timeout      int    `json:"timeout_sec"`
}

func ValidID(id string) bool { return identifier.MatchString(id) }
func (r Role) Validate() error {
	if !ValidID(r.ID) || r.ID == PlannerID || r.ID == SupervisorID || r.Name == "" || len(r.Name) > 128 || len(r.Model) > 128 ||
		strings.ContainsAny(r.Model, " \t\r\n\x00") || strings.HasPrefix(r.Model, "-") || len(r.SystemPrompt) > 8000 ||
		r.Timeout < 10 || r.Timeout > 1800 {
		return errors.New("invalid role settings")
	}
	if r.Permission != "workspace_write" && r.Permission != "read_only" && r.Permission != "strict" {
		return errors.New("invalid permission policy")
	}
	return nil
}

type Reject struct {
	Goto       string `json:"goto" yaml:"goto"`
	MaxRetries int    `json:"max_retries" yaml:"max_retries"`
}
type Step struct {
	ID         string   `json:"id" yaml:"id"`
	Role       string   `json:"role,omitempty" yaml:"role,omitempty"`
	Type       string   `json:"type,omitempty" yaml:"type,omitempty"`
	Prompt     string   `json:"prompt_template,omitempty" yaml:"prompt_template,omitempty"`
	Message    string   `json:"message,omitempty" yaml:"message,omitempty"`
	Inputs     []string `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	Outputs    []string `json:"outputs,omitempty" yaml:"outputs,omitempty"`
	Acceptance string   `json:"acceptance,omitempty" yaml:"acceptance,omitempty"`
	OnReject   *Reject  `json:"on_reject,omitempty" yaml:"on_reject,omitempty"`
}

func (s Step) Gate() bool { return s.Type == "human_approval" }

type Workflow struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description,omitempty"`
	MaxTurns    int    `json:"max_total_turns" yaml:"max_total_turns"`
	Steps       []Step `json:"steps" yaml:"steps"`
}

func Parse(input string) (Workflow, error) {
	var w Workflow
	if len(input) > MaxDocument {
		return w, errors.New("workflow YAML too large")
	}
	d := yaml.NewDecoder(strings.NewReader(input))
	d.KnownFields(true)
	if err := d.Decode(&w); err != nil {
		return w, err
	}
	if d.Decode(new(any)) != io.EOF {
		return w, errors.New("expected one YAML document")
	}
	return w, w.Validate()
}

func Artifact(rel string) bool {
	return strings.HasPrefix(rel, ".atelier/") && winfs.Relative(rel) == nil && rel != PlanPath && rel != DecisionPath
}
func (w Workflow) Validate() error {
	if !ValidID(w.ID) || w.Name == "" || len(w.Name) > 128 || len(w.Description) > 2048 ||
		w.MaxTurns < 1 || w.MaxTurns > 40 || len(w.Steps) < 1 || len(w.Steps) > 16 {
		return errors.New("invalid workflow metadata")
	}
	seen := make(map[string]int, len(w.Steps))
	available := map[string]bool{}
	for index, s := range w.Steps {
		if !ValidID(s.ID) || s.ID == PlannerID || s.ID == SupervisorID {
			return errors.New("invalid step id")
		}
		if _, ok := seen[s.ID]; ok {
			return errors.New("duplicate step id")
		}
		seen[s.ID] = index
		if s.Gate() {
			if s.Message == "" || len(s.Message) > 2000 || s.Role != "" || s.Prompt != "" || s.OnReject != nil || len(s.Inputs)+len(s.Outputs) > 0 {
				return errors.New("invalid human approval step")
			}
			continue
		}
		if s.Type != "" && s.Type != "agent" || !ValidID(s.Role) || s.Prompt == "" || len(s.Prompt) > 8000 || len(s.Acceptance) > 2000 || len(s.Inputs) > 16 || len(s.Outputs) > 16 {
			return errors.New("invalid execution step")
		}
		if _, err := template.New(s.ID).Option("missingkey=error").Parse(s.Prompt); err != nil {
			return err
		}
		for _, input := range s.Inputs {
			if !Artifact(input) || !available[strings.ToLower(input)] {
				return fmt.Errorf("input %s has no earlier producer", input)
			}
		}
		for _, output := range s.Outputs {
			if !Artifact(output) {
				return fmt.Errorf("invalid artifact %s", output)
			}
			available[strings.ToLower(output)] = true
		}
		if s.OnReject != nil {
			target, ok := seen[s.OnReject.Goto]
			if !ok || target >= index || w.Steps[target].Gate() || s.OnReject.MaxRetries < 1 || s.OnReject.MaxRetries > 8 || len(s.Outputs) == 0 {
				return errors.New("invalid review fallback")
			}
		}
	}
	return nil
}

type State struct {
	Cursor    int
	Turns     int
	Retries   map[string]int
	Feedback  string
	Gate      string
	Visited   []string
	Planned   bool
	Supervise bool
}

var ErrTurns = errors.New("workflow reached max_total_turns")
var ErrRetries = errors.New("review reached max_retries")

func (s *State) Admit(limit int) error {
	if s.Turns >= limit {
		return ErrTurns
	}
	s.Turns++
	return nil
}

func (s *State) Next(w Workflow, passed bool, feedback string) error {
	if s.Cursor >= len(w.Steps) || s.Cursor < 0 {
		return errors.New("workflow has no current step")
	}
	step := w.Steps[s.Cursor]
	s.Visited = append(s.Visited, step.ID)
	if passed {
		if step.OnReject != nil {
			s.Feedback = ""
		}
		s.Cursor++
		return nil
	}
	if step.OnReject == nil {
		return errors.New("workflow step rejected")
	}
	if s.Retries == nil {
		s.Retries = map[string]int{}
	}
	if s.Retries[step.ID] >= step.OnReject.MaxRetries {
		return ErrRetries
	}
	s.Retries[step.ID]++
	s.Feedback = feedback
	for i, candidate := range w.Steps {
		if candidate.ID == step.OnReject.Goto {
			s.Cursor = i
			return nil
		}
	}
	return errors.New("review fallback target missing")
}

func (s *State) Approve(w Workflow, approved bool) error {
	if s.Cursor >= len(w.Steps) || !w.Steps[s.Cursor].Gate() || w.Steps[s.Cursor].ID != s.Gate {
		return errors.New("no matching gate is pending")
	}
	if !approved {
		return errors.New("workflow approval rejected")
	}
	s.Visited = append(s.Visited, s.Gate)
	s.Gate = ""
	s.Cursor++
	return nil
}

func (s Step) Render(goal, feedback string) (string, error) {
	t, err := template.New(s.ID).Option("missingkey=error").Parse(s.Prompt)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err = t.Execute(&out, struct{ TaskGoal, Feedback string }{goal, feedback}); err != nil {
		return "", err
	}
	if out.Len() > 48000 {
		return "", errors.New("rendered prompt too large")
	}
	fmt.Fprintf(&out, "\n输入交接文件：%s\n输出交接文件：%s\n验收条件：%s", strings.Join(s.Inputs, ", "), strings.Join(s.Outputs, ", "), s.Acceptance)
	return out.String(), nil
}

func ReadArtifact(root *os.Root, rel string) ([]byte, error) {
	if !Artifact(rel) && rel != PlanPath && rel != DecisionPath {
		return nil, errors.New("invalid artifact path")
	}
	for name := rel; name != "."; name = path.Dir(name) {
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || name == rel && !info.Mode().IsRegular() {
			return nil, errors.New("artifact must be a regular file")
		}
	}
	file, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, MaxDocument+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxDocument {
		return nil, errors.New("handoff exceeds size limit")
	}
	return raw, nil
}

func DecodeJSON(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func Review(raw []byte) (bool, string, error) {
	var outcome struct {
		Passed *bool    `json:"passed"`
		Issues []string `json:"issues"`
	}
	if err := DecodeJSON(raw, &outcome); err != nil {
		return false, "", err
	}
	if outcome.Passed == nil {
		return false, "", errors.New("review is missing its passed flag")
	}
	feedback := strings.Join(outcome.Issues, "\n")
	if len(feedback) > 4000 {
		return false, "", errors.New("review feedback exceeds limit")
	}
	return *outcome.Passed, feedback, nil
}
