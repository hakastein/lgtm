// Package settings loads the lgtm settings of a repository: the built-in
// defaults, the personal file, the repository's file and the local file, merged
// in that order.
package settings

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	kyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/rundir"
)

const (
	FileName      = "lgtm.yaml"
	LocalFileName = "lgtm.local.yaml"
)

//go:embed defaults.yaml
var defaults []byte

type Settings struct {
	// SkillDirs are the directories the harness reads skills from.
	SkillDirs []string `json:"skill-dirs,omitempty" yaml:"skill-dirs,omitempty"`
	// Models is the model of every agent role that names none.
	Models []string `json:"models,omitempty" yaml:"models,omitempty"`
	// Roles is the catalogue of roles; the states of Pipeline seat them.
	Roles    map[string]Role `json:"roles" yaml:"roles"`
	Pipeline machine.Machine `json:"pipeline" yaml:"pipeline"`
	Tools    map[string]Tool `json:"tools,omitempty" yaml:"tools,omitempty"`
	// Orchestrator is what the orchestrator itself works with.
	Orchestrator Orchestrator `json:"orchestrator,omitzero" yaml:"orchestrator,omitempty"`
	// Prices is where the LiteLLM price list comes from: an https URL or a file.
	Prices string   `json:"prices" yaml:"prices"`
	Hooks  []string `json:"hooks,omitempty" yaml:"hooks,omitempty"`
	// Limits maps a harness to its subscription windows, and each window to the percent of it at which roles on
	// the harness stop. Window names are the harness's own, such as five_hour and seven_day.
	Limits map[string]map[string]float64 `json:"limits,omitempty" yaml:"limits,omitempty"`
	// Branch is the name of the task's branch: a task's value, pinned when the branch is made; empty is none.
	Branch string `json:"branch,omitempty" yaml:"branch,omitempty"`
	// Worktree is the path of a task's working tree, with {id} for the task ID; a relative path is taken from the
	// run's directory.
	Worktree string `json:"worktree" yaml:"worktree"`
	// Sources maps each setting that does not come from the built-in defaults, by its dotted path, to the layer
	// that set it last: a settings file, "run" or "task <ID>". Load derives it; no layer sets it.
	Sources map[string]string `json:"sources,omitempty" yaml:"sources,omitempty"`
}

// Layer is a document of settings given outside the settings files: the values of a run or of a task.
type Layer struct {
	// Source names the layer in Settings.Sources: "run" or "task <ID>".
	Source string
	// Doc is the layer's settings as YAML or JSON.
	Doc []byte
}

// StoredValues are the values of a run: its own document and the document of each task given values of its own. A
// nil document is none.
type StoredValues struct {
	Run   []byte
	Tasks map[string][]byte
}

// Layers are what a scope loads over the settings files: the run's document for the run (task ""), and for a task the
// run's document and then the task's.
func (v StoredValues) Layers(task string) []Layer {
	var out []Layer
	if v.Run != nil {
		out = append(out, Layer{Source: "run", Doc: v.Run})
	}
	if doc := v.Tasks[task]; task != "" && doc != nil {
		out = append(out, Layer{Source: "task " + task, Doc: doc})
	}
	return out
}

// CheckChange refuses doc as the new document of the task, or of the run when task is empty, when a scope it affects
// loads before the change and does not load after it; a nil doc removes the document. A run change affects the run's
// scope and that of each task with values, a task change that task's scope. A scope that does not load before blocks
// nothing, so values that stopped loading can be repaired. load is the caller's load of the settings files with the
// layers over them.
func (v StoredValues) CheckChange(task string, doc []byte, load func(...Layer) error) error {
	after := v
	after.Tasks = maps.Clone(v.Tasks)
	scopes := []string{task}
	if task == "" {
		after.Run = doc
		scopes = append(scopes, slices.Sorted(maps.Keys(v.Tasks))...)
	} else if doc == nil {
		delete(after.Tasks, task)
	} else {
		if after.Tasks == nil {
			after.Tasks = map[string][]byte{}
		}
		after.Tasks[task] = doc
	}
	for _, scope := range scopes {
		err := load(after.Layers(scope)...)
		if err == nil || load(v.Layers(scope)...) != nil {
			continue
		}
		if scope == "" {
			return fmt.Errorf("the run would no longer load: %w", err)
		}
		return fmt.Errorf("task %s would no longer load: %w", scope, err)
	}
	return nil
}

// Role is performed by a child agent on Models, or by Command.
type Role struct {
	File       string   `json:"file,omitempty" yaml:"file,omitempty"`
	Assignment string   `json:"assignment,omitempty" yaml:"assignment,omitempty"`
	Models     []string `json:"models,omitempty" yaml:"models,omitempty"`
	Command    string   `json:"command,omitempty" yaml:"command,omitempty"`
	// Harness is the harness a command role runs in, by its driver name; its subscription is the one the role
	// spends. A role with Models runs in the orchestrator's harness and leaves it empty.
	Harness string   `json:"harness,omitempty" yaml:"harness,omitempty"`
	Skills  []string `json:"skills,omitempty" yaml:"skills,omitempty"`
	// Helpers are roles this role hands parts of its work to while it works.
	Helpers []string `json:"helpers,omitempty" yaml:"helpers,omitempty"`
	// Tools is derived: the tools whose For names this role or all.
	Tools       []string `json:"tools,omitempty" yaml:"tools,omitempty"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
}

// NameModel returns the model segment for a launch's file name: empty when the role has fewer than two models, else
// model. It refuses a model not among Models, and an empty model when Models has two or more.
func (r Role) NameModel(model string) (string, error) {
	if len(r.Models) == 0 {
		if model != "" {
			return "", fmt.Errorf("role takes no model, got %q", model)
		}
		return "", nil
	}
	if len(r.Models) == 1 {
		if model != "" && model != r.Models[0] {
			return "", fmt.Errorf("model %q is not %q", model, r.Models[0])
		}
		return "", nil
	}
	if model == "" {
		return "", fmt.Errorf("model is required: choose one of %s", strings.Join(r.Models, ", "))
	}
	if !slices.Contains(r.Models, model) {
		return "", fmt.Errorf("model %q is not one of %s", model, strings.Join(r.Models, ", "))
	}
	return model, nil
}

type Tool struct {
	For     []string `json:"for" yaml:"for"`
	Purpose string   `json:"purpose,omitempty" yaml:"purpose,omitempty"`
	// Skill teaches the tool; every role the tool is for loads it.
	Skill       string `json:"skill,omitempty" yaml:"skill,omitempty"`
	Check       string `json:"check" yaml:"check"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// Orchestrator names the skills the orchestrator loads and its soul; Tools is derived.
type Orchestrator struct {
	Skills []string `json:"skills,omitempty" yaml:"skills,omitempty"`
	// Soul is the file of how the orchestrator speaks with the owner; empty means none.
	Soul  string   `json:"soul,omitempty" yaml:"soul,omitempty"`
	Tools []string `json:"tools,omitempty" yaml:"tools,omitempty"`
}

// Paths returns the settings files of a repository in merge order.
func Paths(configDir, repo string) []string {
	return []string{
		filepath.Join(configDir, "lgtm", FileName),
		filepath.Join(repo, FileName),
		filepath.Join(repo, LocalFileName),
	}
}

// Load reads the settings of the repository repo with the personal settings under configDir.
//
// It merges the built-in defaults, each settings file that exists in the order of Paths, then each layer in order:
// maps merge key by key, a list or a value replaces the one before it, and null removes the key. Load fails when no settings file exists,
// when a file or a layer does not parse or names a key the settings do not have, or when the merged settings are
// invalid; the error lists every problem found.
func Load(configDir, repo string, layers ...Layer) (*Settings, error) {
	merged := koanf.New(".")
	if err := merged.Load(rawbytes.Provider(defaults), kyaml.Parser()); err != nil {
		return nil, fmt.Errorf("defaults: %w", err)
	}
	sources := map[string]string{}
	add := func(source string, doc []byte) error {
		layer := koanf.New(".")
		if err := layer.Load(rawbytes.Provider(doc), kyaml.Parser()); err != nil {
			return fmt.Errorf("%s: %w", source, err)
		}
		if layer.Exists("sources") {
			return fmt.Errorf("%s: sources is derived: lgtm config shows where each setting comes from", source)
		}
		// A pipeline is one machine: a layer's pipeline replaces the one before it instead of patching it.
		if layer.Exists("pipeline") {
			merged.Delete("pipeline")
			for key := range sources {
				if strings.HasPrefix(key, "pipeline.") {
					delete(sources, key)
				}
			}
		}
		for _, key := range layer.Keys() {
			sources[key] = source
		}
		return merged.Merge(layer)
	}
	found := false
	for _, path := range Paths(configDir, repo) {
		doc, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		found = true
		if err := add(path, doc); err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, fmt.Errorf("no settings: none of %s exists; invoke the setup-lgtm skill to write one", strings.Join(Paths(configDir, repo), ", "))
	}
	for _, l := range layers {
		if err := add(l.Source, l.Doc); err != nil {
			return nil, err
		}
	}

	data, err := json.Marshal(withoutNulls(merged.Raw()))
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	var s Settings
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	if len(sources) > 0 {
		s.Sources = sources
	}
	return &s, nil
}

// A null in a layer removes the key from the layers before it.
func withoutNulls(m map[string]any) map[string]any {
	for key, value := range m {
		switch v := value.(type) {
		case nil:
			delete(m, key)
		case map[string]any:
			withoutNulls(v)
		}
	}
	return m
}

// Values merges, over the values in base, the settings files and the key=value pairs, in that order, and returns the
// result as JSON. A key is a dotted path of the settings, such as limits.claude.seven_day; a value is read as YAML, so
// [a, b] is a list and 80 a number. The pairs apply one at a time, so a later pair wins over an earlier one. An empty
// base starts from no values.
func Values(base []byte, files, pairs []string) ([]byte, error) {
	merged, err := parseValues(base)
	if err != nil {
		return nil, err
	}
	for _, path := range files {
		if err := merged.Load(file.Provider(path), kyaml.Parser()); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	for _, pair := range pairs {
		key, text, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("%s: want key=value", pair)
		}
		var value any
		if err := yaml.Unmarshal([]byte(text), &value); err != nil {
			return nil, fmt.Errorf("%s: %w", pair, err)
		}
		if err := merged.Load(confmap.Provider(map[string]any{key: value}, "."), nil); err != nil {
			return nil, fmt.Errorf("%s: %w", pair, err)
		}
	}
	return json.Marshal(merged.Raw())
}

// Unset removes each dotted key, with everything under it, from the values in base and returns the rest as JSON, or
// nil when nothing is left. A key that base does not hold is refused.
func Unset(base []byte, keys []string) ([]byte, error) {
	values, err := parseValues(base)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if !values.Exists(key) {
			return nil, fmt.Errorf("no key %s", key)
		}
		values.Delete(key)
	}
	raw := values.Raw()
	if len(raw) == 0 {
		return nil, nil
	}
	return json.Marshal(raw)
}

func parseValues(base []byte) (*koanf.Koanf, error) {
	values := koanf.New(".")
	if len(base) > 0 {
		if err := values.Load(rawbytes.Provider(base), kyaml.Parser()); err != nil {
			return nil, fmt.Errorf("values: %w", err)
		}
	}
	return values, nil
}

func (s *Settings) validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	problems = s.Pipeline.Validate(func(name string) bool { _, ok := s.Roles[name]; return ok })
	seated := map[string]bool{}
	for _, step := range s.Pipeline.Order() {
		state, _ := s.Pipeline.State(step)
		for _, name := range state.Meta.Roles {
			if _, ok := s.Roles[name]; ok {
				seated[name] = true
			}
		}
	}
	for queue := slices.Sorted(maps.Keys(seated)); len(queue) > 0; queue = queue[1:] {
		for _, helper := range s.Roles[queue[0]].Helpers {
			if _, ok := s.Roles[helper]; !ok {
				add("roles.%s.helpers: %s is not in roles", queue[0], helper)
				continue
			}
			if !seated[helper] {
				seated[helper] = true
				queue = append(queue, helper)
			}
		}
	}
	allRoles := slices.Sorted(maps.Keys(seated))
	for _, name := range allRoles {
		if err := rundir.Segment(name); err != nil {
			add("roles.%s: %v", name, err)
		}
		role := s.Roles[name]
		if len(role.Tools) > 0 {
			add("roles.%s.tools is derived: name the role in tools.<tool>.for", name)
		}
		if role.Harness != "" && role.Command == "" {
			add("roles.%s.harness is for a command role; a role with models runs in the orchestrator's harness", name)
		}
		if role.Command != "" && len(role.Models) > 0 {
			add("roles.%s has both models and command", name)
			continue
		}
		if role.Command == "" && len(role.Models) == 0 {
			role.Models = s.Models
			s.Roles[name] = role
		}
		if role.Command == "" && len(role.Models) == 0 {
			add("roles.%s needs models or command, or a top-level models", name)
			continue
		}
		models := role.Models
		if len(models) == 0 {
			models = []string{""}
		}
		seenModels := map[string]int{}
		for _, model := range models {
			seenModels[model]++
			if seenModels[model] == 2 {
				add("roles.%s.models: %s is listed twice", name, model)
			}
			if seenModels[model] > 1 {
				continue
			}
			nameModel, err := role.NameModel(model)
			if err != nil {
				add("roles.%s.models: %v", name, err)
				continue
			}
			if nameModel != "" {
				if err := rundir.Segment(nameModel); err != nil {
					add("roles.%s.models: %v", name, err)
					continue
				}
			}
			if err := rundir.CheckLaunch(name, nameModel, allRoles); err != nil {
				add("roles.%s: %v", name, err)
			}
		}
	}
	for name := range s.Roles {
		if !seated[name] {
			delete(s.Roles, name)
		}
	}
	for name, tool := range s.Tools {
		if tool.Check == "" {
			add("tools.%s needs check", name)
		}
		if len(tool.For) == 0 {
			add("tools.%s needs for", name)
		}
		for _, who := range tool.For {
			if !s.validFor(who) {
				add("tools.%s: for %q is not a role, orchestrator or all", name, who)
			}
		}
	}
	if len(s.Orchestrator.Tools) > 0 {
		add("orchestrator.tools is derived: name orchestrator in tools.<tool>.for")
	}
	for harness, windows := range s.Limits {
		for window, percent := range windows {
			if percent <= 0 || percent > 100 {
				add("limits.%s.%s is a percent of the window, above 0 and at most 100", harness, window)
			}
		}
	}
	if s.Prices == "" {
		add("prices names no price list")
	}
	if s.Worktree == "" {
		add("worktree names no working tree: .lgtm/worktrees/{id}, or . for the run's own checkout")
	}
	if len(problems) == 0 {
		s.giveRolesTheirTools()
		return nil
	}
	sort.Strings(problems)
	return errors.New("settings:\n  " + strings.Join(problems, "\n  "))
}

// StepHelpers returns the helpers of step's roles, transitively in breadth-first order, each once, leaving out roles
// seated at step.
func (s *Settings) StepHelpers(step string) []string {
	state, ok := s.Pipeline.State(step)
	if !ok || state.Final() || len(state.States) > 0 || len(state.Meta.Roles) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(state.Meta.Roles))
	for _, name := range state.Meta.Roles {
		seen[name] = true
	}
	var helpers []string
	queue := slices.Clone(state.Meta.Roles)
	for i := 0; i < len(queue); i++ {
		for _, name := range s.Roles[queue[i]].Helpers {
			if seen[name] {
				continue
			}
			seen[name] = true
			helpers = append(helpers, name)
			queue = append(queue, name)
		}
	}
	return helpers
}

// Seat checks that role is seated at step and returns the model segment for its file name through NameModel.
func (s *Settings) Seat(step, role, model string) (string, error) {
	state, ok := s.Pipeline.State(step)
	if !ok || state.Final() || len(state.States) > 0 || !slices.Contains(state.Meta.Roles, role) {
		return "", fmt.Errorf("role %s is not seated at step %s", role, step)
	}
	r, ok := s.Roles[role]
	if !ok {
		return "", fmt.Errorf("role %s is not in roles", role)
	}
	name, err := r.NameModel(model)
	if err != nil {
		return "", fmt.Errorf("role %s at step %s: %w", role, step, err)
	}
	return name, nil
}

// TaskWorktree returns the absolute path of the working tree of task id in the run whose directory is main.
func (s *Settings) TaskWorktree(main, id string) string {
	path := ExpandHome(strings.ReplaceAll(s.Worktree, "{id}", id))
	if !filepath.IsAbs(path) {
		path = filepath.Join(main, path)
	}
	return filepath.Clean(path)
}

// validFor reports whether who is a seated role, the orchestrator or everyone.
func (s *Settings) validFor(who string) bool {
	_, isRole := s.Roles[who]
	return isRole || who == "all" || who == "orchestrator"
}

// ToolNames returns the tools in a stable order.
func (s *Settings) ToolNames() []string {
	names := make([]string, 0, len(s.Tools))
	for name := range s.Tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// giveRolesTheirTools fills the Tools of each role and of the orchestrator, and adds the tools' skills to their Skills.
func (s *Settings) giveRolesTheirTools() {
	hasSkill := func(list []string, target string) bool {
		want := skillName(target)
		return slices.ContainsFunc(list, func(item string) bool { return skillName(item) == want })
	}
	for _, toolName := range s.ToolNames() {
		tool := s.Tools[toolName]
		if slices.Contains(tool.For, "all") || slices.Contains(tool.For, "orchestrator") {
			s.Orchestrator.Tools = append(s.Orchestrator.Tools, toolName)
			if tool.Skill != "" && !hasSkill(s.Orchestrator.Skills, tool.Skill) {
				s.Orchestrator.Skills = append(s.Orchestrator.Skills, tool.Skill)
			}
		}
		for roleName, role := range s.Roles {
			forAll := slices.Contains(tool.For, "all") && role.Command == ""
			if !forAll && !slices.Contains(tool.For, roleName) {
				continue
			}
			role.Tools = append(role.Tools, toolName)
			if tool.Skill != "" && role.Command == "" && !hasSkill(role.Skills, tool.Skill) {
				role.Skills = append(role.Skills, tool.Skill)
			}
			s.Roles[roleName] = role
		}
	}
}
