package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-playground/validator/v10"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/machine"
)

// A workflow name is one segment of a dotted settings path.
var workflowName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

var rules = newRules()

func newRules() *validator.Validate {
	v := validator.New()
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		return name
	})
	never := func(validator.FieldLevel) bool { return false }
	for tag, rule := range map[string]validator.Func{
		"workflowname": func(fl validator.FieldLevel) bool { return workflowName.MatchString(fl.Field().String()) },
		"harness":      func(fl validator.FieldLevel) bool { return slices.Contains(Harnesses, fl.Field().String()) },
		"moved":        never,
		"derived":      never,
	} {
		if err := v.RegisterValidation(tag, rule); err != nil {
			panic(err)
		}
	}
	v.RegisterStructValidation(settingsRules, Settings{})
	v.RegisterStructValidation(machineRules, machine.Machine{})
	return v
}

func settingsRules(sl validator.StructLevel) {
	s := sl.Current().Interface().(Settings)
	report := func(value any, at, tag string) { sl.ReportError(value, at, at, tag, "") }

	if _, ok := s.Workflows[s.Workflow]; !ok {
		report(s.Workflow, "workflow", "workflow")
	}
	seated := s.seated()
	for _, name := range slices.Sorted(maps.Keys(seated)) {
		role := s.Roles[name]
		for _, helper := range role.Helpers {
			if _, ok := s.Roles[helper]; !ok {
				report(helper, "roles."+name+".helpers", "role")
			}
		}
		switch {
		case role.Command != "" && len(role.Models) > 0:
			report(nil, "roles."+name, "both")
		case role.Command == "" && len(role.Models) == 0 && len(s.Models) == 0:
			report(nil, "roles."+name, "performer")
		}
		if role.Harness != "" && role.Command == "" {
			report(role.Harness, "roles."+name+".harness", "command")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Tools)) {
		for _, who := range s.Tools[name].For {
			if !seated[who] && who != "all" && who != machine.Orchestrator {
				report(who, "tools."+name+".for", "for")
			}
		}
	}
}

func machineRules(sl validator.StructLevel) {
	m := sl.Current().Interface().(machine.Machine)
	s := sl.Top().Interface().(*Settings)
	isRole := func(name string) bool { _, ok := s.Roles[name]; return ok }
	for _, p := range m.Validate("", isRole) {
		sl.ReportError(nil, p.At, p.At, "machine", p.Message)
	}
}

func message(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "min":
		if k := fe.Kind(); k == reflect.Slice || k == reflect.Map {
			return "must hold at least " + fe.Param()
		}
		return "must be at least " + fe.Param()
	case "gt":
		return "must be above " + fe.Param()
	case "lte":
		return "must be at most " + fe.Param()
	case "eq":
		return fmt.Sprintf("must be %s, not %v", fe.Param(), fe.Value())
	case "oneof":
		return fmt.Sprintf("%v is not one of %s", fe.Value(), fe.Param())
	case "workflowname":
		return "a workflow name is letters and digits, starting with a letter"
	case "harness":
		return fmt.Sprintf("%v is not one of %s", fe.Value(), strings.Join(Harnesses, ", "))
	case "moved":
		return "pipeline is now a workflow: move it to workflows.task, or to workflows.<name> with workflow: <name>; the setup-lgtm skill moves it"
	case "derived":
		return "is derived, not set: lgtm config shows it"
	case "workflow":
		return fmt.Sprintf("%v is not in workflows", fe.Value())
	case "role":
		return fmt.Sprintf("%v is not in roles", fe.Value())
	case "both":
		return "has both models and command"
	case "performer":
		return "needs models or command, or a top-level models"
	case "command":
		return "is for a command role; a role with models runs in the orchestrator's harness"
	case "for":
		return fmt.Sprintf("%v is not a role, orchestrator or all", fe.Value())
	case "machine":
		return fe.Param()
	}
	return fe.Error()
}

type problem struct {
	at, message string
	// from is the setting whose layers the problem names.
	from string
}

func (s *Settings) validate() []problem {
	var errs validator.ValidationErrors
	if err := rules.Struct(s); !errors.As(err, &errs) {
		if err != nil {
			return []problem{{message: err.Error()}}
		}
		return nil
	}
	problems := make([]problem, 0, len(errs))
	for _, fe := range errs {
		// The namespace is Settings.workflows[task].states..., with a dot left after a rule on a whole struct.
		_, at, _ := strings.Cut(fe.Namespace(), ".")
		at = strings.TrimSuffix(strings.NewReplacer("[", ".", "]", "").Replace(at), ".")
		from := at
		if fe.Tag() == "required" {
			// A missing setting is the fault of the layer that gave what holds it.
			from, _, _ = cutLast(at, ".")
		}
		problems = append(problems, problem{at, message(fe), from})
	}
	return problems
}

func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

var (
	errorLine    = regexp.MustCompile(`^line (\d+): (.*)$`)
	unknownField = regexp.MustCompile(`^field \S+ not found in type `)
)

// The decoder names a line of the document, not a path, so its errors are placed by the line.
func decode(tree map[string]any) (*Settings, []problem, error) {
	doc, err := yaml.Marshal(tree)
	if err != nil {
		return nil, nil, fmt.Errorf("settings: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(doc))
	dec.KnownFields(true)
	var s Settings
	err = dec.Decode(&s)
	var typeErr *yaml.TypeError
	switch {
	case errors.As(err, &typeErr):
	case err != nil && !errors.Is(err, io.EOF):
		return nil, nil, fmt.Errorf("settings: %w", err)
	default:
		return &s, nil, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal(doc, &root); err != nil {
		return nil, nil, fmt.Errorf("settings: %w", err)
	}
	var problems []problem
	for _, e := range typeErr.Errors {
		m := errorLine.FindStringSubmatch(e)
		if m == nil {
			problems = append(problems, problem{message: e})
			continue
		}
		line, _ := strconv.Atoi(m[1])
		text := m[2]
		// A value of the wrong kind of collection is reported at the line where the collection starts, its first key.
		whole := strings.Contains(text, "!!map") || strings.Contains(text, "!!seq")
		if unknownField.MatchString(text) {
			text, whole = "unknown key", false
		}
		at, _ := pathAt(&root, line, whole, "")
		problems = append(problems, problem{at, text, at})
	}
	return nil, problems, nil
}

func pathAt(n *yaml.Node, line int, whole bool, at string) (string, bool) {
	collection := func(n *yaml.Node) bool { return n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode }
	join := func(key string) string {
		if at == "" {
			return key
		}
		return at + "." + key
	}
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			if p, ok := pathAt(c, line, whole, at); ok {
				return p, true
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if whole && collection(value) && value.Line == line || !whole && key.Line == line {
				return join(key.Value), true
			}
			if p, ok := pathAt(value, line, whole, join(key.Value)); ok {
				return p, true
			}
		}
	case yaml.SequenceNode:
		for i, e := range n.Content {
			if whole == collection(e) && e.Line == line && (whole || e.Kind == yaml.ScalarNode) {
				return join(strconv.Itoa(i)), true
			}
			if p, ok := pathAt(e, line, whole, join(strconv.Itoa(i))); ok {
				return p, true
			}
		}
	}
	return "", false
}
