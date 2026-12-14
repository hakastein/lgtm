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

	kmaps "github.com/knadh/koanf/maps"
	kyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/machine"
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
	// Roles is the catalogue of roles; the states of the workflows seat them.
	Roles map[string]Role `json:"roles" yaml:"roles"`
	// Workflows are the state machines a task may go through, by name.
	Workflows map[string]*machine.Machine `json:"workflows" yaml:"workflows"`
	// Workflow names the workflow a task goes through.
	Workflow string          `json:"workflow" yaml:"workflow"`
	Tools    map[string]Tool `json:"tools,omitempty" yaml:"tools,omitempty"`
	// Orchestrator is what the orchestrator itself works with.
	Orchestrator Orchestrator `json:"orchestrator,omitzero" yaml:"orchestrator,omitempty"`
	// Prices is where the LiteLLM price list comes from: an https URL or a file.
	Prices string   `json:"prices" yaml:"prices"`
	Hooks  []string `json:"hooks,omitempty" yaml:"hooks,omitempty"`
	// Limits maps a harness to its subscription windows, and each window to the percent of it at which roles on
	// the harness stop. Window names are the harness's own, such as five_hour and seven_day.
	Limits map[string]map[string]float64 `json:"limits,omitempty" yaml:"limits,omitempty"`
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
		raw, err := kyaml.Parser().Unmarshal(doc)
		if err != nil {
			return fmt.Errorf("%s: %w", source, err)
		}
		layer, workflows, err := readLayer(source, raw)
		if err != nil {
			return err
		}
		if layer.Exists("sources") {
			return fmt.Errorf("%s: sources is derived: lgtm config shows where each setting comes from", source)
		}
		if layer.Exists("pipeline") {
			return fmt.Errorf("%s: pipeline is now a workflow: move it to workflows.task, or to workflows.<name> with workflow: <name>; the setup-lgtm skill moves it", source)
		}
		if err := mergeWhole(merged, layer, workflows); err != nil {
			return fmt.Errorf("%s: %w", source, err)
		}
		for _, name := range workflows {
			at := "workflows." + name
			for key := range sources {
				if key == at || strings.HasPrefix(key, at+".") {
					delete(sources, key)
				}
			}
		}
		for _, key := range layer.Keys() {
			sources[key] = source
		}
		return nil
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

// readLayer turns the keys of a layer's document into strings, as koanf needs them, and returns the document as a
// koanf layer with the names of the workflows it sets. A workflow name is one segment of a dotted path, so it refuses
// a name with a dot, and two keys that turn into one name, such as 0x1 and "1".
func readLayer(source string, raw map[string]any) (*koanf.Koanf, []string, error) {
	if keys, ok := raw["workflows"].(map[any]any); ok {
		if a, b, ok := sameName(keys); ok {
			return nil, nil, fmt.Errorf("%s: workflows: %s and %s are one workflow name: keep one", source, a, b)
		}
	}
	kmaps.IntfaceKeysToStrings(raw)
	// koanf splits keys at dots, so the names are read from the document.
	workflows, _ := raw["workflows"].(map[string]any)
	names := slices.Sorted(maps.Keys(workflows))
	for _, name := range names {
		if strings.Contains(name, ".") {
			return nil, nil, fmt.Errorf("%s: workflows: a workflow name holds no dot: %s", source, name)
		}
	}
	layer := koanf.New(".")
	if err := layer.Load(confmap.Provider(raw, ""), nil); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", source, err)
	}
	return layer, names, nil
}

// sameName returns, as YAML writes them, two keys of m that turn into one string.
func sameName(m map[any]any) (string, string, bool) {
	byName := map[string][]string{}
	for key := range m {
		text, _ := yaml.Marshal(key)
		name := fmt.Sprintf("%v", key)
		byName[name] = append(byName[name], strings.TrimSpace(string(text)))
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		if keys := byName[name]; len(keys) > 1 {
			slices.Sort(keys)
			return keys[0], keys[1], true
		}
	}
	return "", "", false
}

// mergeWhole merges a layer into merged and gives each workflow the layer sets whole: a workflow is one machine, so
// the layer's replaces the one before rather than adding to it.
func mergeWhole(merged, layer *koanf.Koanf, workflows []string) error {
	for _, name := range workflows {
		merged.Delete("workflows." + name)
	}
	return merged.Merge(layer)
}

// Values merges, over the values in base, the settings files and then the key=value pairs, and returns the result as
// JSON. An empty base starts from no values. A key is a dotted path of the settings, such as limits.claude.seven_day; a
// value is read as YAML, so [a, b] is a list and 80 a number. A pair replaces the value at its key whole, the one in base
// too. A file or a pair gives each workflow it sets whole; a pair inside a workflow patches it, so Values refuses a
// result that holds a workflow without initial or states.
func Values(base []byte, files, pairs []string) ([]byte, error) {
	merged := koanf.New(".")
	if len(base) > 0 {
		if err := merged.Load(rawbytes.Provider(base), kyaml.Parser()); err != nil {
			return nil, fmt.Errorf("values: %w", err)
		}
	}
	for _, path := range files {
		doc, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		raw, err := kyaml.Parser().Unmarshal(doc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		layer, workflows, err := readLayer(path, raw)
		if err != nil {
			return nil, err
		}
		if err := mergeWhole(merged, layer, workflows); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	for _, pair := range pairs {
		if err := set(merged, pair); err != nil {
			return nil, err
		}
	}
	if err := everyWorkflowWhole(merged); err != nil {
		return nil, err
	}
	return json.Marshal(merged.Raw())
}

// set replaces the value at the key of a key=value pair whole.
func set(merged *koanf.Koanf, pair string) error {
	key, text, ok := strings.Cut(pair, "=")
	if !ok || key == "" {
		return fmt.Errorf("--set %s: want key=value", pair)
	}
	var value any
	if err := yaml.Unmarshal([]byte(text), &value); err != nil {
		return fmt.Errorf("--set %s: %w", pair, err)
	}
	raw := kmaps.Unflatten(map[string]any{key: value}, ".")
	merged.Delete(key)
	if insideWorkflow(key) {
		return merged.Load(confmap.Provider(raw, ""), nil)
	}
	source := "--set " + key
	layer, workflows, err := readLayer(source, raw)
	if err != nil {
		return err
	}
	if err := mergeWhole(merged, layer, workflows); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	return nil
}

// insideWorkflow reports whether key lies inside one workflow, such as workflows.task.initial.
func insideWorkflow(key string) bool {
	name, ok := strings.CutPrefix(key, "workflows.")
	return ok && strings.Contains(name, ".")
}

// everyWorkflowWhole refuses values that hold a workflow without initial or states: a pair inside a workflow patches
// only a workflow the same values hold whole, never one from another layer.
func everyWorkflowWhole(values *koanf.Koanf) error {
	workflows, _ := values.Get("workflows").(map[string]any)
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(workflows)) {
		w, isMap := workflows[name].(map[string]any)
		if workflows[name] == nil || isMap && w["initial"] != nil && w["states"] != nil {
			continue
		}
		errs = append(errs, fmt.Errorf("workflows.%s: a workflow is given whole: give it with -f, or set it whole in this run's or task's values first", name))
	}
	return errors.Join(errs...)
}

func (s *Settings) validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	isRole := func(name string) bool { _, ok := s.Roles[name]; return ok }
	if _, ok := s.Workflows[s.Workflow]; !ok {
		add("workflow: %q is not in workflows", s.Workflow)
	}
	seated := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(s.Workflows)) {
		w := s.Workflows[name]
		problems = append(problems, w.Validate("workflows."+name, isRole)...)
		for _, step := range w.Order() {
			state, _ := w.State(step)
			for _, role := range state.Meta.Roles {
				if isRole(role) {
					seated[role] = true
				}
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
	for name := range seated {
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
	if len(problems) == 0 {
		s.giveRolesTheirTools()
		return nil
	}
	sort.Strings(problems)
	return errors.New("settings:\n  " + strings.Join(problems, "\n  "))
}

func (s *Settings) Machine() *machine.Machine {
	return s.Workflows[s.Workflow]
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
	for _, toolName := range s.ToolNames() {
		tool := s.Tools[toolName]
		if slices.Contains(tool.For, "all") || slices.Contains(tool.For, "orchestrator") {
			s.Orchestrator.Tools = append(s.Orchestrator.Tools, toolName)
			if tool.Skill != "" && !slices.Contains(s.Orchestrator.Skills, tool.Skill) {
				s.Orchestrator.Skills = append(s.Orchestrator.Skills, tool.Skill)
			}
		}
		for roleName, role := range s.Roles {
			forAll := slices.Contains(tool.For, "all") && role.Command == ""
			if !forAll && !slices.Contains(tool.For, roleName) {
				continue
			}
			role.Tools = append(role.Tools, toolName)
			if tool.Skill != "" && role.Command == "" && !slices.Contains(role.Skills, tool.Skill) {
				role.Skills = append(role.Skills, tool.Skill)
			}
			s.Roles[roleName] = role
		}
	}
}
