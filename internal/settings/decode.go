package settings

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/go-playground/validator/v10"
	"github.com/go-viper/mapstructure/v2"

	"github.com/hakastein/lgtm/internal/machine"
)

// decode reads a document of settings into its type and lists every key the type does not have and every value of
// another type by its dotted path.
func decode(source string, doc map[string]any) (*Settings, error) {
	var s Settings
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result: &s, TagName: "json", ErrorUnused: true, RootName: root,
		MatchName:  func(key, field string) bool { return key == field },
		DecodeHook: mapstructure.ComposeDecodeHookFunc(machine.TransitionForms, strict),
	})
	if err != nil {
		return nil, err
	}
	if err := dec.Decode(doc); err != nil {
		problems := decodeProblems(err)
		slices.Sort(problems)
		return nil, problemBlock(source, problems...)
	}
	return &s, nil
}

func problemBlock(source string, lines ...string) error {
	return errors.New(source + ":\n  " + strings.Join(lines, "\n  "))
}

// strict refuses what mapstructure would take: a fraction for any integer kind, .nan and .inf, a null in a list for
// an empty value, and the key "-", the tag of the derived fields. It also decodes an empty YAML list as a nil slice
// so validator's required and excluded_with (which test IsNil on slices) treat [] the same as omitted.
func strict(_, to reflect.Type, value any) (any, error) {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%v is not a number", v)
		}
		if isInteger(to.Kind()) && math.Trunc(v) != v {
			return nil, fmt.Errorf("%v is not a whole number", v)
		}
	case []any:
		if slices.Contains(v, nil) {
			return nil, errors.New("an item of the list is null")
		}
		if len(v) == 0 && to.Kind() == reflect.Slice {
			return reflect.Zero(to).Interface(), nil
		}
	case map[string]any:
		if _, ok := v["-"]; ok && to.Kind() == reflect.Struct {
			return nil, errors.New("has invalid keys: -")
		}
	}
	return value, nil
}

func isInteger(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	}
	return false
}

// root names the document itself in mapstructure's paths; decodeProblems takes it off.
const root = "settings"

func decodeProblems(err error) []string {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var out []string
		for _, e := range joined.Unwrap() {
			out = append(out, decodeProblems(e)...)
		}
		return out
	}
	if field, ok := err.(*mapstructure.DecodeError); ok {
		name := strings.TrimPrefix(strings.TrimPrefix(field.Name(), root), ".")
		if name == "" {
			return []string{field.Unwrap().Error()}
		}
		return []string{dotted(name) + ": " + field.Unwrap().Error()}
	}
	if inner := errors.Unwrap(err); inner != nil {
		return decodeProblems(inner)
	}
	return []string{err.Error()}
}

func dotted(path string) string { return strings.NewReplacer("[", ".", "]", "").Replace(path) }

var rules = func() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		return name
	})
	return v
}()

// fieldProblems lists the fields that break the rule of their validate tag.
func fieldProblems(s *Settings) []string {
	var broken validator.ValidationErrors
	if !errors.As(rules.Struct(s), &broken) {
		return nil
	}
	var out []string
	for _, f := range broken {
		_, path, _ := strings.Cut(f.Namespace(), ".")
		out = append(out, dotted(path)+": "+reason(f))
	}
	return out
}

func reason(f validator.FieldError) string {
	switch f.Tag() {
	case "required":
		return "is required"
	case "gt":
		return "must be above " + f.Param()
	case "lte":
		return "must be at most " + f.Param()
	case "excluded_with":
		return "cannot be set together with " + peerKey(f)
	case "excluded_without":
		return "can be set only together with " + peerKey(f)
	}
	if f.Param() != "" {
		return "breaks the rule " + f.Tag() + "=" + f.Param()
	}
	return "breaks the rule " + f.Tag()
}

func peerKey(f validator.FieldError) string {
	parent := parentStructType(reflect.TypeFor[Settings](), f.StructNamespace())
	fields := strings.Fields(f.Param())
	for i, name := range fields {
		if parent != nil {
			if sf, ok := parent.FieldByName(name); ok {
				if key, _, _ := strings.Cut(sf.Tag.Get("json"), ","); key != "" && key != "-" {
					fields[i] = key
					continue
				}
			}
		}
		fields[i] = strings.ToLower(name)
	}
	return strings.Join(fields, " ")
}

func parentStructType(root reflect.Type, structNS string) reflect.Type {
	parts := splitNamespace(structNS)
	if len(parts) < 2 {
		return nil
	}
	cur := root
	for _, seg := range parts[1 : len(parts)-1] {
		name, rest, hasIndex := strings.Cut(seg, "[")
		for cur.Kind() == reflect.Pointer {
			cur = cur.Elem()
		}
		if cur.Kind() != reflect.Struct {
			return nil
		}
		sf, ok := cur.FieldByName(name)
		if !ok {
			return nil
		}
		cur = sf.Type
		if hasIndex {
			for range strings.Count("["+rest, "[") {
				for cur.Kind() == reflect.Pointer {
					cur = cur.Elem()
				}
				switch cur.Kind() {
				case reflect.Map, reflect.Slice, reflect.Array:
					cur = cur.Elem()
				default:
					return nil
				}
			}
		}
	}
	for cur.Kind() == reflect.Pointer {
		cur = cur.Elem()
	}
	if cur.Kind() != reflect.Struct {
		return nil
	}
	return cur
}

func splitNamespace(ns string) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(ns); i++ {
		switch ns[i] {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		case '.':
			if depth == 0 {
				parts = append(parts, ns[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, ns[start:])
}
