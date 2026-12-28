package pipeline_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func TestTheReferenceWorkflowsRouteByWhereTheTaskCameFrom(t *testing.T) {
	const defect = "task=NEEDS_FIX,tests=PASS"
	toDevelopment := []string{"DONE", "NO_TESTS", "DONE"}
	developmentSteps := []string{"prepare", "design", "development"}
	fourRounds := slices.Repeat([]string{defect, "FIX", "DONE"}, 4)
	fourRoundsSteps := slices.Repeat([]string{"review", "root-cause", "development"}, 4)
	for _, tc := range []struct {
		name, file string
		inputs     []string
		steps      []string
	}{
		{
			"tickets merged into the default branch need no pull request of their own", "acceptance.js",
			[]string{"DEFAULT_BRANCH", "PASS,PASS,PASS"},
			[]string{"prepare", "verify", "decision"},
		},
		{
			"a branch of the parent item goes through CI", "acceptance.js",
			[]string{"OWN_BRANCH", "PASS,PASS,PASS"},
			[]string{"prepare", "verify", "ci"},
		},
		{
			"dropped review findings leave QA to do", "task.js",
			[]string{"DONE", "NO_TESTS", "DONE", defect, "PASS"},
			[]string{"prepare", "design", "development", "review", "root-cause", "qa"},
		},
		{
			"dropped QA findings leave nothing to do before CI", "task.js",
			[]string{"DONE", "NO_TESTS", "DONE", defect, "PASS", "NEEDS_FIX", "PASS"},
			[]string{"prepare", "design", "development", "review", "root-cause", "qa", "root-cause", "ci"},
		},
		{
			"a blocking finding left after four rounds of fixes goes to the owner", "task.js",
			slices.Concat(toDevelopment, fourRounds, []string{defect, "FIX", "NEEDS_DECISION"}),
			slices.Concat(developmentSteps, fourRoundsSteps, []string{"review", "root-cause", "open-findings", "stuck"}),
		},
		{
			"minor review findings left after four rounds of fixes go on to QA", "task.js",
			slices.Concat(toDevelopment, fourRounds, []string{defect, "FIX", "MINOR_ONLY"}),
			slices.Concat(developmentSteps, fourRoundsSteps, []string{"review", "root-cause", "open-findings", "qa"}),
		},
		{
			"minor QA findings left after four rounds of fixes go on to CI", "task.js",
			slices.Concat(toDevelopment, fourRounds, []string{"PASS,PASS", "NEEDS_FIX", "FIX", "MINOR_ONLY"}),
			slices.Concat(developmentSteps, fourRoundsSteps, []string{"review", "qa", "root-cause", "open-findings", "ci"}),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap, err := workflow.BuildDir(context.Background(), filepath.Join("..", "..", "skills", "setup-lgtm", "workflows"), tc.file)
			require.NoError(t, err)
			res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, tc.inputs...))
			require.NoError(t, err)
			var steps []string
			for _, s := range res.Steps {
				steps = append(steps, s.Step)
			}
			assert.Equal(t, tc.steps, steps)
		})
	}
}
