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

	jsonpatch "github.com/evanphx/json-patch/v5"
	"go.yaml.in/yaml/v3"
)

const (
	FileName      = "lgtm.yaml"
	LocalFileName = "lgtm.local.yaml"
)

//go:embed defaults.yaml
var defaults []byte

// Steps are the steps of the pipeline, in order.
var Steps = []string{"design", "design-review", "development", "review", "qa"}

type Settings struct {
	// SkillDirs are the directories the harness reads skills from.
	SkillDirs []string `json:"skill-dirs,omitempty" yaml:"skill-dirs,omitempty"`
	// Models is the model of every agent role that names none.
	Models []string `json:"models,omitempty" yaml:"models,omitempty"`
	// Roles is the catalogue of roles; Pipeline seats them at steps.
	Roles    map[string]Role     `json:"roles" yaml:"roles"`
	Pipeline map[string][]string `json:"pipeline" yaml:"pipeline"`
	Tools    map[string]Tool     `json:"tools,omitempty" yaml:"tools,omitempty"`
	// Orchestrator is what the orchestrator itself works with.
	Orchestrator Orchestrator `json:"orchestrator,omitzero" yaml:"orchestrator,omitempty"`
	// ReviewRounds is how many review rounds a task gets before the owner decides.
	ReviewRounds int `json:"review-rounds" yaml:"review-rounds"`
	// Prices is where the LiteLLM price list comes from: an https URL or a file.
	Prices string   `json:"prices" yaml:"prices"`
	Hooks  []string `json:"hooks,omitempty" yaml:"hooks,omitempty"`
	// Limits maps a harness to its subscription windows, and each window to the percent of it at which roles on
	// the harness stop. Window names are the harness's own, such as five_hour and seven_day.
	Limits map[string]map[string]float64 `json:"limits,omitempty" yaml:"limits,omitempty"`
	// Overridden lists the repository's entries the local file replaces or removes.
	Overridden []string `json:"overridden,omitempty" yaml:"overridden,omitempty"`
	// Overrides holds the patches Load applied over the files, keyed by Override.Scope. Settings files cannot set it.
	Overrides map[string]any `json:"overrides,omitempty" yaml:"overrides,omitempty"`
}

// Override is a JSON Merge Patch over the settings files, kept outside them: for a whole run or for one task.
type Override struct {
	// Scope names what the patch is for, as lgtm config shows it: "run" or "task <ID>".

	Scope string
	// Patch is the JSON document of the patch.
	Patch []byte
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

// Orchestrator names the skills the orchestrator loads; Tools is derived.
type Orchestrator struct {
	Skills []string `json:"skills,omitempty" yaml:"skills,omitempty"`
	Tools  []string `json:"tools,omitempty" yaml:"tools,omitempty"`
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
// It merges the built-in defaults, then each settings file that exists, then each override in order, every one as a
// JSON Merge Patch (RFC 7396) over the result so far, and validates what comes out. Load fails when no settings file
// exists, when a file or an override does not parse, or when the merged settings are invalid; the error lists every
// problem found.
func Load(configDir, repo string, overrides ...Override) (*Settings, error) {
	base := map[string]any{}
	if err := yaml.Unmarshal(defaults, &base); err != nil {
		return nil, fmt.Errorf("defaults: %w", err)
	}
	merged, err := json.Marshal(base)
	if err != nil {
		return nil, fmt.Errorf("defaults: %w", err)
	}
	var repoDoc, localDoc map[string]any
	found := false
	for i, path := range Paths(configDir, repo) {
		doc, err := readYAML(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		found = true
		switch i {
		case 1:
			repoDoc = doc
		case 2:
			localDoc = doc
		}
		patch, err := json.Marshal(doc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if merged, err = jsonpatch.MergePatch(merged, patch); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if !found {
		return nil, fmt.Errorf("no settings: none of %s exists; invoke the setup-lgtm skill to write one", strings.Join(Paths(configDir, repo), ", "))
	}
	scopes := map[string]any{}
	for _, o := range overrides {
		var doc any
		if err := json.Unmarshal(o.Patch, &doc); err != nil {
			return nil, fmt.Errorf("overrides of %s: %w", o.Scope, err)
		}
		scopes[o.Scope] = doc
		if merged, err = jsonpatch.MergePatch(merged, o.Patch); err != nil {
			return nil, fmt.Errorf("overrides of %s: %w", o.Scope, err)
		}
	}

	var s Settings
	dec := json.NewDecoder(bytes.NewReader(merged))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	if s.Overrides != nil {
		return nil, errors.New("settings:\n  overrides is derived: lgtm set writes them")
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	s.Overridden = overridden(repoDoc, localDoc)
	if len(scopes) > 0 {
		s.Overrides = scopes
	}
	return &s, nil
}

func readYAML(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc := map[string]any{}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return doc, nil
}

// overridden names the section.entry pairs present in both documents.
func overridden(repo, local map[string]any) []string {
	var out []string
	for section, entries := range local {
		localEntries, ok := entries.(map[string]any)
		if !ok {
			continue
		}
		repoEntries, _ := repo[section].(map[string]any)
		for name := range localEntries {
			if _, ok := repoEntries[name]; ok {
				out = append(out, section+"."+name)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (s *Settings) validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	seated := map[string]bool{}
	for step, names := range s.Pipeline {
		if !slices.Contains(Steps, step) {
			add("pipeline.%s is not a step; steps are %s", step, strings.Join(Steps, ", "))
			continue
		}
		for _, name := range names {
			if _, ok := s.Roles[name]; !ok {
				add("pipeline.%s: %s is not in roles", step, name)
				continue
			}
			seated[name] = true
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
	if s.ReviewRounds < 1 {
		add("review-rounds is at least 1")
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
