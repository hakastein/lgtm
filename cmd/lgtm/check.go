package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hakastein/smith/drivers"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/usage"
)

func modelFindings(ctx context.Context, performers []pipeline.Performer) []pipeline.Finding {
	models := usage.ModelsByHarness(performers)
	programs := usage.FindPrograms(slices.Collect(maps.Keys(models)))
	answers := usage.CheckModels(ctx, programs, models)
	var out []pipeline.Finding
	for _, s := range usage.ModelSupports(performers, answers) {
		out = append(out, pipeline.Finding{Level: s.Level(), Text: modelLine(s)})
	}
	return out
}

func modelLine(s usage.ModelSupport) string {
	places := strings.Join(s.Places, ", ")
	switch {
	case s.Unread != "":
		return fmt.Sprintf("models: %s is not read: %s", s.Harness, s.Unread)
	case s.Harness == "":
		return fmt.Sprintf("models: %s is not checked: no harness is set for %s", s.Model, places)
	case s.Check.Refused == drivers.RefusedModel && len(s.Check.Offered) > 0:
		return fmt.Sprintf("models: %s has no %s, only %s: %s", s.Harness, s.Model.Name, strings.Join(s.Check.Offered, ", "), places)
	case s.Check.Refused == drivers.RefusedModel:
		return fmt.Sprintf("models: %s has no %s: %s", s.Harness, s.Model.Name, places)
	case s.Check.Refused == drivers.RefusedEffort && len(s.Check.Offered) > 0:
		return fmt.Sprintf("models: %s runs %s at %s, not at %s: %s", s.Harness, s.Model.Name, strings.Join(s.Check.Offered, ", "), s.Model.Effort, places)
	case s.Check.Refused == drivers.RefusedEffort:
		return fmt.Sprintf("models: %s runs %s only without an effort, not at %s: %s", s.Harness, s.Model.Name, s.Model.Effort, places)
	default:
		return fmt.Sprintf("models: %s runs %s", s.Harness, s.Model)
	}
}
