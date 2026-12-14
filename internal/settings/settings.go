// Package settings loads the lgtm settings of a repository: the built-in
// defaults, the personal file, the repository's file and the local file, merged
// in that order, then the values of the run and of the task.
package settings

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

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

// Harnesses are the harnesses LGTM reads, by their driver names.
var Harnesses = []string{"antigravity", "claude", "codex"}

// Settings is the merged settings of a repository, validated, with what they derive filled.
type Settings struct {
	// SkillDirs are the directories the harness reads skills from.
	SkillDirs []string `yaml:"skill-dirs,omitempty"`
	// Models is the model of every agent role that names none.
	Models []string `yaml:"models,omitempty"`
	// Roles is the catalogue of roles; the states of the workflows seat them.
	Roles map[string]Role `yaml:"roles" validate:"dive"`
	// Workflows are the state machines a task may go through, by name.
	Workflows map[string]*machine.Machine `yaml:"workflows" validate:"required,dive,keys,workflowname,endkeys,required"`
	// Workflow names the workflow a task goes through.
	Workflow string `yaml:"workflow"`
	// Pipeline holds what a layer gives under the key the workflows moved from, to refuse it with where they went.
	Pipeline any             `yaml:"pipeline,omitempty" validate:"omitempty,moved"`
	Tools    map[string]Tool `yaml:"tools,omitempty" validate:"dive"`
	// Orchestrator is what the orchestrator itself works with.
	Orchestrator Orchestrator `yaml:"orchestrator,omitempty"`
	// Prices is where the LiteLLM price list comes from: an https URL or a file.
	Prices string   `yaml:"prices" validate:"required"`
	Hooks  []string `yaml:"hooks,omitempty" validate:"dive,harness"`
	// Limits maps a harness to its subscription windows, and each window to the percent of it at which roles on
	// the harness stop. Window names are the harness's own, such as five_hour and seven_day.
	Limits map[string]map[string]float64 `yaml:"limits,omitempty" validate:"dive,keys,harness,endkeys,dive,gt=0,lte=100"`
	// Sources maps each setting that does not come from the built-in defaults, by its dotted path, to the layer
	// that set it last: a settings file, "run" or "task <ID>". Load derives it; no layer sets it.
	Sources map[string]string `yaml:"sources,omitempty" validate:"omitempty,derived"`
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
	File       string   `yaml:"file,omitempty"`
	Assignment string   `yaml:"assignment,omitempty"`
	Models     []string `yaml:"models,omitempty"`
	Command    string   `yaml:"command,omitempty"`
	// Harness is the harness a command role runs in, by its driver name; its subscription is the one the role
	// spends. A role with Models runs in the orchestrator's harness and leaves it empty.
	Harness string   `yaml:"harness,omitempty" validate:"omitempty,excluded_without=Command,harness"`
	Skills  []string `yaml:"skills,omitempty"`
	// Helpers are roles this role hands parts of its work to while it works.
	Helpers []string `yaml:"helpers,omitempty"`
	// Tools is derived: the tools whose For names this role or all.
	Tools       []string `yaml:"tools,omitempty" validate:"omitempty,derived"`
	Description string   `yaml:"description,omitempty"`
}

type Tool struct {
	For     []string `yaml:"for" validate:"min=1"`
	Purpose string   `yaml:"purpose,omitempty"`
	// Skill teaches the tool; every role the tool is for loads it.
	Skill       string `yaml:"skill,omitempty"`
	Check       string `yaml:"check" validate:"required"`
	Description string `yaml:"description,omitempty"`
}

// Orchestrator names the skills the orchestrator loads and its soul; Tools is derived.
type Orchestrator struct {
	Skills []string `yaml:"skills,omitempty"`
	// Soul is the file of how the orchestrator speaks with the owner; empty means none.
	Soul  string   `yaml:"soul,omitempty"`
	Tools []string `yaml:"tools,omitempty" validate:"omitempty,derived"`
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
// It parses the built-in defaults, each settings file that exists in the order of Paths, then each layer, and merges
// them in that order: maps merge key by key, a list or a value replaces the one before it, null removes the key, and a
// layer that sets a workflow gives it whole. It decodes the merged settings strictly, validates them and fills what
// they derive. Load fails when no settings file exists or a source does not parse; otherwise its error lists every
// problem as <path>: <message>.
func Load(configDir, repo string, layers ...Layer) (*Settings, error) {
	tree := koanf.New(".")
	if err := merge(tree, nil, "defaults", defaults); err != nil {
		return nil, err
	}
	sources := map[string]string{}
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
		if err := merge(tree, sources, path, doc); err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, fmt.Errorf("no settings: none of %s exists; invoke the setup-lgtm skill to write one", strings.Join(Paths(configDir, repo), ", "))
	}
	for _, l := range layers {
		if err := merge(tree, sources, l.Source, l.Doc); err != nil {
			return nil, err
		}
	}

	s, problems, err := decode(withoutNulls(tree.Raw()))
	if err != nil {
		return nil, err
	}
	if len(problems) == 0 {
		problems = s.validate()
	}
	if len(problems) > 0 {
		return nil, failed(problems, sources)
	}
	s.derive()
	if len(sources) > 0 {
		s.Sources = sources
	}
	return s, nil
}

// merge merges the settings of doc into tree, each workflow doc sets replacing the one of its name whole. A non-nil
// sources takes source as the layer of each key doc sets.
func merge(tree *koanf.Koanf, sources map[string]string, source string, doc []byte) error {
	layer := koanf.New(".")
	if err := layer.Load(rawbytes.Provider(doc), kyaml.Parser()); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	for _, name := range layer.MapKeys("workflows") {
		at := "workflows." + name
		tree.Delete(at)
		for key := range sources {
			if key == at || strings.HasPrefix(key, at+".") {
				delete(sources, key)
			}
		}
	}
	if err := tree.Merge(layer); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if sources != nil {
		for _, key := range layer.Keys() {
			sources[key] = source
		}
	}
	return nil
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

// Values merges, over the values in base, the settings files and then the key=value pairs, and returns the result as
// JSON: a layer for Load, which validates it. An empty base starts from no values. A file gives each workflow it sets
// whole, as in Load. A key is a dotted path of the settings, such as limits.claude.seven_day; a value is read as YAML,
// so [a, b] is a list and 80 a number. A pair replaces the value at its key whole, the one in base too.
func Values(base []byte, files, pairs []string) ([]byte, error) {
	tree := koanf.New(".")
	if len(base) > 0 {
		if err := merge(tree, nil, "values", base); err != nil {
			return nil, err
		}
	}
	for _, path := range files {
		doc, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := merge(tree, nil, path, doc); err != nil {
			return nil, err
		}
	}
	for _, pair := range pairs {
		key, text, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("--set %s: want key=value", pair)
		}
		var value any
		if err := yaml.Unmarshal([]byte(text), &value); err != nil {
			return nil, fmt.Errorf("--set %s: %w", pair, err)
		}
		tree.Delete(key)
		if err := tree.Load(confmap.Provider(map[string]any{key: value}, "."), nil); err != nil {
			return nil, fmt.Errorf("--set %s: %w", pair, err)
		}
	}
	return json.Marshal(tree.Raw())
}

func failed(problems []problem, sources map[string]string) error {
	slices.SortFunc(problems, func(a, b problem) int {
		return cmp.Or(slices.Compare(strings.Split(a.at, "."), strings.Split(b.at, ".")), strings.Compare(a.message, b.message))
	})
	lines := make([]string, 0, len(problems))
	for _, p := range problems {
		line := p.at + ": " + p.message
		if from := sourcesOf(p.from, sources); len(from) > 0 {
			line += " (from " + strings.Join(from, ", ") + ")"
		}
		lines = append(lines, line)
	}
	return errors.New("settings:\n  " + strings.Join(slices.Compact(lines), "\n  "))
}

func sourcesOf(path string, sources map[string]string) []string {
	var out []string
	for key, source := range sources {
		if path != "" && (key == path || strings.HasPrefix(key, path+".") || strings.HasPrefix(path, key+".")) {
			out = append(out, source)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// derive removes the roles no workflow seats, gives the top-level models to each role that has neither models nor a
// command, and gives the roles and the orchestrator their tools.
func (s *Settings) derive() {
	seated := s.seated()
	for name, role := range s.Roles {
		if !seated[name] {
			delete(s.Roles, name)
			continue
		}
		if role.Command == "" && len(role.Models) == 0 {
			role.Models = s.Models
			s.Roles[name] = role
		}
	}
	s.giveRolesTheirTools()
}

func (s *Settings) seated() map[string]bool {
	seated := map[string]bool{}
	var queue []string
	seat := func(name string) {
		if _, ok := s.Roles[name]; ok && !seated[name] {
			seated[name] = true
			queue = append(queue, name)
		}
	}
	for _, w := range s.Workflows {
		if w == nil {
			continue
		}
		for _, step := range w.Order() {
			state, _ := w.State(step)
			for _, role := range state.Meta.Roles {
				seat(role)
			}
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		for _, helper := range s.Roles[queue[0]].Helpers {
			seat(helper)
		}
	}
	return seated
}

// Machine returns the workflow a task goes through.
func (s *Settings) Machine() *machine.Machine {
	return s.Workflows[s.Workflow]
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

// giveRolesTheirTools gives each tool, and its skill, to whom its For names; "all" names the orchestrator and every
// role without a command, and a command role takes no skill.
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
