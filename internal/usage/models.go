package usage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/hakastein/smith/drivers"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
)

// ModelAnswer is what one harness returned for the models it was asked about.
type ModelAnswer struct {
	Models []drivers.Model
	Checks []drivers.ModelCheck // in the order of Models, as smith returns them
	Err    error                // the harness did not answer; Checks is then empty
}

// ModelSupport is whether a harness runs a model at an effort.
type ModelSupport struct {
	Harness string         // empty when the harness of Places is unknown
	Model   settings.Model // zero when Unread is set
	Places  []string       // the performers that use it; empty when Unread is set
	Check   drivers.ModelCheck
	Unread  string // why the harness gave no answer, in one line
}

// Level returns Fail when the harness did not answer or refused the model or effort,
// Skip when no harness is known, and OK otherwise.
func (s ModelSupport) Level() pipeline.Level {
	switch {
	case s.Unread != "", s.Check.Refused != "":
		return pipeline.Fail
	case s.Harness == "":
		return pipeline.Skip
	default:
		return pipeline.OK
	}
}

// ModelsByHarness returns the distinct models and efforts to ask each known harness about,
// in the order of performers. Performers without a harness are omitted.
func ModelsByHarness(performers []pipeline.Performer) map[string][]drivers.Model {
	out := map[string][]drivers.Model{}
	seen := map[string]map[drivers.Model]bool{}
	for _, p := range performers {
		if p.Harness == "" {
			continue
		}
		m := drivers.Model(p.Model)
		if seen[p.Harness] == nil {
			seen[p.Harness] = map[drivers.Model]bool{}
		}
		if seen[p.Harness][m] {
			continue
		}
		seen[p.Harness][m] = true
		out[p.Harness] = append(out[p.Harness], m)
	}
	return out
}

// CheckModels asks each harness in parallel whether it runs its models, using the paths already found in programs.
// A harness whose program has an error is not launched; its lookup error is returned as ModelAnswer.Err.
func CheckModels(ctx context.Context, programs map[string]Program, models map[string][]drivers.Model) map[string]ModelAnswer {
	out := make(map[string]ModelAnswer, len(models))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, list := range models {
		if len(list) == 0 {
			continue
		}
		wg.Go(func() {
			ans := ModelAnswer{Models: list}
			d, err := get(name)
			switch {
			case err != nil:
				ans.Err = err
			case programs[name].Err != nil:
				ans.Err = programs[name].Err
			default:
				ans.Checks, ans.Err = d.models(ctx, drivers.Settings{Bin: programs[name].Path}, nil, list)
			}
			mu.Lock()
			out[name] = ans
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// ModelSupports matches each performer's harness, model and effort against answers and merges repeated performers
// into one entry sorted by harness, model name and effort.
func ModelSupports(performers []pipeline.Performer, answers map[string]ModelAnswer) []ModelSupport {
	type key struct {
		harness string
		model   settings.Model
	}
	places := map[key][]string{}
	harnesses := map[string]bool{}
	for _, p := range performers {
		k := key{p.Harness, p.Model}
		places[k] = append(places[k], p.At)
		if p.Harness != "" {
			harnesses[p.Harness] = true
		}
	}

	failed := map[string]bool{}
	var out []ModelSupport
	for harness := range harnesses {
		ans, ok := answers[harness]
		switch {
		case !ok:
			failed[harness] = true
			out = append(out, ModelSupport{Harness: harness, Unread: "no answer"})
		case ans.Err != nil:
			failed[harness] = true
			reason := oneLine(ans.Err.Error())
			if reason == "" {
				reason = "no answer"
			}
			out = append(out, ModelSupport{Harness: harness, Unread: reason})
		}
	}

	for k, at := range places {
		if k.harness == "" {
			out = append(out, ModelSupport{Model: k.model, Places: at})
			continue
		}
		if failed[k.harness] {
			continue
		}
		ans := answers[k.harness]
		// A zero drivers.ModelCheck means accepted, so an absent check must fail as unread rather than fall through.
		i := slices.Index(ans.Models, drivers.Model(k.model))
		if i < 0 || i >= len(ans.Checks) {
			out = append(out, ModelSupport{Harness: k.harness, Unread: fmt.Sprintf("no answer for %s", k.model)})
			continue
		}
		out = append(out, ModelSupport{Harness: k.harness, Model: k.model, Places: at, Check: ans.Checks[i]})
	}

	slices.SortFunc(out, func(a, b ModelSupport) int {
		return cmp.Or(
			cmp.Compare(a.Harness, b.Harness),
			cmp.Compare(a.Model.Name, b.Model.Name),
			cmp.Compare(a.Model.Effort, b.Model.Effort),
			cmp.Compare(a.Unread, b.Unread),
		)
	})
	return out
}
