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
		raw, err := parse(source, doc)
		if err != nil {
			return err
		}
		layer, workflows, err := mergeLayer(merged, source, raw)
		if err != nil {
			return err
		}
		if layer.Exists("sources") {
			return fmt.Errorf("%s: sources is derived: lgtm config shows where each setting comes from", source)
		}
		if layer.Exists("pipeline") {
			return fmt.Errorf("%s: pipeline is now a workflow: move it to workflows.task, or to workflows.<name> with workflow: <name>; the setup-lgtm skill moves it", source)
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

func parse(source string, doc []byte) (map[string]any, error) {
	raw, err := kyaml.Parser().Unmarshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return raw, nil
}

func mergeLayer(merged *koanf.Koanf, source string, raw map[string]any) (*koanf.Koanf, []string, error) {
	// YAML gives a map with a key such as 1 as map[any]any.
	kmaps.IntfaceKeysToStrings(raw)
	// koanf splits keys at dots, so the workflow names are read from raw, not from koanf.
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
	for _, name := range names {
		merged.Delete("workflows." + name)
	}
	return layer, names, merged.Merge(layer)
}

// Values merges, over the values in base, the settings files and the key=value pairs, in that order, and returns the
// result as JSON. A key is a dotted path of the settings, such as limits.claude.seven_day; a value is read as YAML, so
// [a, b] is a list and 80 a number; a later pair of the same key replaces it. An empty base starts from no values. A
// file, or a pair whose key is workflows or workflows.<name>, gives each workflow it sets whole; a pair with a longer
// key changes the workflow given before.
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
		raw, err := parse(path, doc)
		if err != nil {
			return nil, err
		}
		if _, _, err := mergeLayer(merged, path, raw); err != nil {
			return nil, err
		}
	}
	type set struct {
		key   string
		value any
	}
	var sets []set
	for _, pair := range pairs {
		key, text, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("--set %s: want key=value", pair)
		}
		var value any
		if err := yaml.Unmarshal([]byte(text), &value); err != nil {
			return nil, fmt.Errorf("--set %s: %w", pair, err)
		}
		sets = append(sets, set{key, value})
	}
	for i, s := range sets {
		if slices.ContainsFunc(sets[i+1:], func(later set) bool { return later.key == s.key }) {
			continue
		}
		raw := kmaps.Unflatten(map[string]any{s.key: s.value}, ".")
		var err error
		if name, ok := strings.CutPrefix(s.key, "workflows."); ok && strings.Contains(name, ".") {
			err = merged.Load(confmap.Provider(raw, ""), nil)
		} else {
			_, _, err = mergeLayer(merged, "--set "+s.key, raw)
		}
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(merged.Raw())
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
