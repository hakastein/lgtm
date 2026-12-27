// Package settings loads the lgtm settings of a repository: the personal file,
// the repository's file and the local file, merged in that order.
package settings

import (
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
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/rundir"
)

const (
	FileName           = "lgtm.yaml"
	LocalFileName      = "lgtm.local.yaml"
	allowedProgramsKey = "allowed-programs"
	allowedProgramsErr = "allowed-programs may only be set in personal or local settings"
)

type Settings struct {
	// SkillDirs are the directories the harness reads skills from.
	SkillDirs []string `json:"skill-dirs,omitempty" yaml:"skill-dirs,omitempty"`
	// Models maps a selector (default, <role>, <step>/<role-or-slot>, <workflow>/<step>/<role-or-slot>) to models.
	Models map[string][]Model `json:"models,omitempty" yaml:"models,omitempty"`
	// Harnesses maps a selector (default, <role>, <step>/<role-or-slot>, <workflow>/<step>/<role-or-slot>) to the
	// harness driver a role runs in; a launch no selector matches runs in the orchestrator's harness.
	Harnesses map[string]string `json:"harnesses,omitempty" yaml:"harnesses,omitempty"`
	// Soul is the file of how the orchestrator speaks with the owner; empty means none.
	Soul string `json:"soul,omitempty" yaml:"soul,omitempty"`
	// Prices is where the LiteLLM price list comes from: an https URL or a file.
	Prices string   `json:"prices" yaml:"prices" validate:"required"`
	Hooks  []string `json:"hooks,omitempty" yaml:"hooks,omitempty"`
	// Limits maps a harness to its subscription windows, and each window to the percent of it at which roles on
	// the harness stop. Window names are the harness's own, such as five_hour and seven_day.
	Limits map[string]map[string]float64 `json:"limits,omitempty" yaml:"limits,omitempty" validate:"dive,dive,gt=0,lte=100"`
	// AllowedPrograms lists executables the addCommand entries of workflow steps may run; personal and local layers only.
	AllowedPrograms []string `json:"allowed-programs,omitempty" yaml:"allowed-programs,omitempty"`
	// LayerSources lists the Source of each loaded layer in merge order (existing settings files, "run", "task <ID>").
	LayerSources []string `json:"-" yaml:"-"`
}

// Model is an entry of a models list. A settings file writes one without an effort as the bare name.
type Model struct {
	Name string `json:"model" yaml:"model"`
	// Effort is the reasoning effort the model works at, by the harness's own name of it; empty means the harness's default.
	Effort string `json:"effort,omitempty" yaml:"effort,omitempty"`
}

// String is the name of the model's launch in file names, stored reports and --model: the model, then its effort.
func (m Model) String() string {
	if m.Effort == "" {
		return m.Name
	}
	return m.Name + " " + m.Effort
}

func (m Model) MarshalYAML() (any, error) {
	if m.Effort == "" {
		return m.Name, nil
	}
	type entry Model
	return entry(m), nil
}

// Layer is a document of settings given outside the settings files: the values of a run or of a task.
type Layer struct {
	// Source names the layer in Settings.LayerSources and validation errors: "run" or "task <ID>".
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

// PersonalDir returns the directory of the personal files of LGTM: ~/.lgtm (%USERPROFILE%\.lgtm on Windows).
func PersonalDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".lgtm"), nil
}

// Paths returns the settings files of a repository in merge order.
func Paths(personalDir, repo string) []string {
	return []string{
		filepath.Join(personalDir, FileName),
		filepath.Join(repo, FileName),
		filepath.Join(repo, LocalFileName),
	}
}

type taggedLayer struct {
	Layer
	allowPrograms bool
}

// Load reads the settings of repo with the personal settings in personalDir: the existing
// files of Paths, and layers in that order. Each layer is decoded strictly against Settings by itself with
// case-sensitive keys before anything is merged; if any layer fails, Load returns every layer's problems grouped by
// source and merges nothing. allowed-programs is accepted only in personal and local files.
func Load(personalDir, repo string, layers ...Layer) (*Settings, error) {
	return LoadWithLocalTrust(personalDir, repo, true, layers...)
}

// LoadWithLocalTrust behaves like Load, except when trustLocal is false the local file (lgtm.local.yaml)
// is not trusted to set allowed-programs (e.g. when tracked by git).
func LoadWithLocalTrust(personalDir, repo string, trustLocal bool, layers ...Layer) (*Settings, error) {
	paths := Paths(personalDir, repo)
	var all []taggedLayer
	for i, path := range paths {
		doc, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		allow := i == 0 || (i == 2 && trustLocal)
		all = append(all, taggedLayer{Layer: Layer{Source: path, Doc: doc}, allowPrograms: allow})
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("no settings: none of %s exists; invoke the setup-lgtm skill to write one", strings.Join(paths, ", "))
	}
	for _, l := range layers {
		all = append(all, taggedLayer{Layer: l, allowPrograms: false})
	}

	decoded := make([]*koanf.Koanf, 0, len(all))
	var problems []error
	for _, l := range all {
		layer, err := decodeLayer(l.Source, l.Doc, l.allowPrograms)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		decoded = append(decoded, layer)
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	merged := koanf.New(".")
	for _, layer := range decoded {
		if err := merged.Merge(layer); err != nil {
			return nil, err
		}
	}

	s, err := decode("settings", withoutNulls(merged.Raw()))
	if err != nil {
		return nil, err
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	s.LayerSources = make([]string, len(all))
	for i, l := range all {
		s.LayerSources[i] = l.Source
	}
	return s, nil
}

func decodeLayer(source string, doc []byte, allowPrograms bool) (*koanf.Koanf, error) {
	layer := koanf.New(".")
	if err := layer.Load(rawbytes.Provider(doc), kyaml.Parser()); err != nil {
		return nil, problemBlock(source, err.Error())
	}
	raw := layer.Raw()
	var lines []string
	if _, err := decode(source, raw); err != nil {
		lines = append(lines, splitBlock(source, err)...)
	}
	if !allowPrograms {
		if _, ok := raw[allowedProgramsKey]; ok {
			lines = append(lines, allowedProgramsErr)
		}
	}
	if len(lines) > 0 {
		slices.Sort(lines)
		return nil, problemBlock(source, lines...)
	}
	return layer, nil
}

func splitBlock(source string, err error) []string {
	msg := strings.TrimPrefix(err.Error(), source+":\n  ")
	return strings.Split(msg, "\n  ")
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

// Values applies settings files and key=value pairs over the stored values in base, in that order, and returns the
// result as JSON. An empty base starts from no values; base is parsed as YAML without decoding so broken stored
// values stay repairable. allowed-programs is refused unconditionally in Values.
func Values(base []byte, files, pairs []string) ([]byte, error) {
	merged, err := parseValues(base)
	if err != nil {
		return nil, err
	}
	var fileLayers []*koanf.Koanf
	var problems []error
	for _, path := range files {
		doc, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		layer, err := decodeLayer(path, doc, false)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		fileLayers = append(fileLayers, layer)
	}
	type pairLayer struct {
		key   string
		layer *koanf.Koanf
	}
	var pairLayers []pairLayer
	for _, pair := range pairs {
		key, text, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			problems = append(problems, problemBlock(pair, "want key=value"))
			continue
		}
		if key == allowedProgramsKey || strings.HasPrefix(key, allowedProgramsKey+".") {
			problems = append(problems, problemBlock(pair, allowedProgramsErr))
			continue
		}
		var value any
		if err := yaml.Unmarshal([]byte(text), &value); err != nil {
			problems = append(problems, problemBlock(pair, err.Error()))
			continue
		}
		layer := koanf.New(".")
		if err := layer.Load(confmap.Provider(map[string]any{key: value}, "."), nil); err != nil {
			problems = append(problems, problemBlock(pair, err.Error()))
			continue
		}
		if _, err := decode(pair, layer.Raw()); err != nil {
			problems = append(problems, err)
			continue
		}
		pairLayers = append(pairLayers, pairLayer{key: key, layer: layer})
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	for _, layer := range fileLayers {
		if err := merged.Merge(layer); err != nil {
			return nil, err
		}
	}
	for _, p := range pairLayers {
		merged.Delete(p.key)
		if err := merged.Merge(p.layer); err != nil {
			return nil, err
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

// ResolveModels returns the live model list for (workflow, step, slot, role) by specificity:
// <workflow>/<step>/<slot>, <workflow>/<step>/<role>, <step>/<slot>, <step>/<role>, <role>, default.
func (s *Settings) ResolveModels(workflow, step, slot, role string) []Model {
	for _, key := range selectorCandidates(workflow, step, slot, role, true) {
		if list, ok := s.Models[key]; ok {
			return slices.Clone(list)
		}
	}
	return nil
}

// ResolveHarness returns the harness driver for (workflow, step, slot, role) by the specificity of ResolveModels; empty
// when no selector matches.
func (s *Settings) ResolveHarness(workflow, step, slot, role string) string {
	for _, key := range selectorCandidates(workflow, step, slot, role, true) {
		if h, ok := s.Harnesses[key]; ok {
			return h
		}
	}
	return ""
}

// ModelsOn returns the models that the selectors of s put on the harness. A model whose selector matches no harness runs
// in the orchestrator's, so it counts for every harness.
func (s *Settings) ModelsOn(harness string) []Model {
	var out []Model
	selectors := slices.AppendSeq(slices.Collect(maps.Keys(s.Models)), maps.Keys(s.Harnesses))
	slices.Sort(selectors)
	for _, sel := range slices.Compact(selectors) {
		var workflow, step, performer string
		switch parts := strings.Split(sel, "/"); len(parts) {
		case 3:
			workflow, step, performer = parts[0], parts[1], parts[2]
		case 2:
			step, performer = parts[0], parts[1]
		default:
			performer = sel
		}
		if h := s.ResolveHarness(workflow, step, performer, performer); h == "" || h == harness {
			out = append(out, s.ResolveModels(workflow, step, performer, performer)...)
		}
	}
	return out
}

func selectorCandidates(workflow, step, slot, role string, withDefault bool) []string {
	var keys []string
	if workflow != "" && step != "" && slot != "" {
		keys = append(keys, workflow+"/"+step+"/"+slot)
	}
	if workflow != "" && step != "" && role != "" && role != slot {
		keys = append(keys, workflow+"/"+step+"/"+role)
	}
	if step != "" && slot != "" {
		keys = append(keys, step+"/"+slot)
	}
	if step != "" && role != "" && role != slot {
		keys = append(keys, step+"/"+role)
	}
	if role != "" {
		keys = append(keys, role)
	}
	if withDefault {
		keys = append(keys, "default")
	}
	return keys
}

func (s *Settings) validate() error {
	problems := fieldProblems(s)
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	for sel, list := range s.Models {
		if err := checkSelector(sel); err != nil {
			add("models.%s: %v", sel, err)
		}
		if len(list) == 0 {
			add("models.%s: must not be empty", sel)
			continue
		}
		seen := map[string]int{}
		for _, m := range list {
			if strings.TrimSpace(m.Name) == "" {
				add("models.%s: model name must not be empty", sel)
				continue
			}
			if m.Effort != "" && strings.TrimSpace(m.Effort) == "" {
				add("models.%s: effort of %s must not be blank", sel, m.Name)
				continue
			}
			launch := m.String()
			seen[launch]++
			if seen[launch] == 2 {
				add("models.%s: %s is listed twice", sel, launch)
			}
			if len(list) >= 2 {
				if err := rundir.Segment(launch); err != nil {
					add("models.%s: %v", sel, err)
				} else if strings.HasSuffix(launch, ".md") {
					add("models.%s: %q must not end in .md", sel, launch)
				}
			}
		}
	}

	for sel, harness := range s.Harnesses {
		if err := checkSelector(sel); err != nil {
			add("harnesses.%s: %v", sel, err)
		}
		if strings.TrimSpace(harness) == "" {
			add("harnesses.%s: must not be empty", sel)
		}
	}

	for _, prog := range s.AllowedPrograms {
		if strings.TrimSpace(prog) == "" {
			add("allowed-programs: program name must not be empty")
		}
	}

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return problemBlock("settings", problems...)
}

func checkSelector(sel string) error {
	if sel == "default" {
		return nil
	}
	parts := strings.Split(sel, "/")
	if len(parts) < 1 || len(parts) > 3 {
		return fmt.Errorf("selector %q must have 1 to 3 slash-separated segments", sel)
	}
	for _, seg := range parts {
		if err := rundir.Segment(seg); err != nil {
			return err
		}
		if strings.HasSuffix(seg, ".md") {
			return fmt.Errorf("%q must not end in .md", seg)
		}
	}
	if parts[len(parts)-1] == "default" {
		return errors.New("default is reserved")
	}
	return nil
}
