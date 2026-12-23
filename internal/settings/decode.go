package settings

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/go-viper/mapstructure/v2"
)

func decode(source string, doc map[string]any) (*Settings, error) {
	var s Settings
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result: &s, TagName: "json", ErrorUnused: true, RootName: root,
		MatchName:  func(key, field string) bool { return key == field },
		DecodeHook: strict,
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

// mapstructure truncates fractions, wraps numbers that do not fit and decodes a timestamp into an empty map or struct;
// validator counts [] as set, so an empty list decodes as absent.
func strict(_, to reflect.Type, value any) (any, error) {
	if to == reflect.TypeFor[Model]() {
		switch v := value.(type) {
		case string:
			return Model{Name: v}, nil
		case map[string]any:
		default:
			return nil, fmt.Errorf("want a model name or {model, effort}, got %v", v)
		}
	}
	switch v := value.(type) {
	case int:
		if isInteger(to.Kind()) && !fitsInteger(big.NewInt(int64(v)), to) {
			return nil, fmt.Errorf("%v is out of range", v)
		}
	case int64:
		if isInteger(to.Kind()) && !fitsInteger(big.NewInt(v), to) {
			return nil, fmt.Errorf("%v is out of range", v)
		}
	case uint64:
		if isInteger(to.Kind()) && !fitsInteger(new(big.Int).SetUint64(v), to) {
			return nil, fmt.Errorf("%v is out of range", v)
		}
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%v is not a number", v)
		}
		if isInteger(to.Kind()) {
			if math.Trunc(v) != v {
				return nil, fmt.Errorf("%v is not a whole number", v)
			}
			n, _ := new(big.Float).SetFloat64(v).Int(nil)
			if !fitsInteger(n, to) {
				return nil, fmt.Errorf("%v is out of range", v)
			}
		}
	case time.Time:
		return nil, fmt.Errorf("%s is a timestamp; quote it for a string", v.Format(time.RFC3339))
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

func fitsInteger(n *big.Int, to reflect.Type) bool {
	z := reflect.New(to).Elem()
	switch to.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return n.IsInt64() && !z.OverflowInt(n.Int64())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return n.IsUint64() && !z.OverflowUint(n.Uint64())
	}
	return true
}

// mapstructure names the document by its Go type, settings.Settings, when RootName is empty; decodeProblems takes root
// off the paths.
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

func segments(path string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '[':
			if depth == 0 && i > start {
				out = append(out, path[start:i])
				start = i
			}
			depth++
		case ']':
			if depth > 0 {
				depth--
				if depth == 0 {
					out = append(out, path[start:i+1])
					start = i + 1
				}
			}
		case '.':
			if depth == 0 {
				if i > start {
					out = append(out, path[start:i])
				}
				start = i + 1
			}
		}
	}
	if start < len(path) {
		out = append(out, path[start:])
	}
	return out
}

func dotted(path string) string {
	segs := segments(path)
	for i, seg := range segs {
		if strings.HasPrefix(seg, "[") && strings.HasSuffix(seg, "]") {
			segs[i] = seg[1 : len(seg)-1]
		}
	}
	return strings.Join(segs, ".")
}

var rules = func() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		return name
	})
	return v
}()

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
	segs := segments(f.StructNamespace())
	if len(segs) < 2 {
		return f.Param()
	}
	cur := reflect.TypeFor[Settings]()
	for _, seg := range segs[1 : len(segs)-1] {
		for cur.Kind() == reflect.Pointer {
			cur = cur.Elem()
		}
		switch {
		case strings.HasPrefix(seg, "[") && (cur.Kind() == reflect.Map || cur.Kind() == reflect.Slice || cur.Kind() == reflect.Array):
			cur = cur.Elem()
		case !strings.HasPrefix(seg, "[") && cur.Kind() == reflect.Struct:
			sf, ok := cur.FieldByName(seg)
			if !ok {
				return f.Param()
			}
			cur = sf.Type
		default:
			return f.Param()
		}
	}
	for cur.Kind() == reflect.Pointer {
		cur = cur.Elem()
	}
	if cur.Kind() != reflect.Struct {
		return f.Param()
	}
	fields := strings.Fields(f.Param())
	for i, name := range fields {
		if sf, ok := cur.FieldByName(name); ok {
			if key, _, _ := strings.Cut(sf.Tag.Get("json"), ","); key != "" && key != "-" {
				fields[i] = key
			}
		}
	}
	return strings.Join(fields, " ")
}
