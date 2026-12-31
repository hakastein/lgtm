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
	const (
		defect           = "task=NEEDS_FIX,tests=PASS,architecture=PASS"
		archDefect       = "task=PASS,tests=PASS,architecture=NEEDS_FIX"
		testDefect       = "task=PASS,tests=NEEDS_FIX,architecture=PASS"
		supervisedDefect = "task=NEEDS_FIX,tests=PASS,architecture=PASS,security-check=PASS"
		unsound          = "architect=NEEDS_FIX,security-assessment=DONE"
	)
	toDevelopment := []string{"DONE", "NO_TESTS", "PASS", "DONE"}
	developmentSteps := []string{"prepare", "architecture", "architecture-review", "development"}
	fourRounds := slices.Repeat([]string{defect, "FIX", "DONE"}, 4)
	fourRoundsSteps := slices.Repeat([]string{"review", "root-cause", "development"}, 4)
	toSupervisedDevelopment := []string{"DONE", "DONE", "architect=PASS,security-assessment=DONE", "APPROVED_NO_TESTS", "DONE"}
	supervisedDevelopmentSteps := []string{"prepare", "architecture", "architecture-review", "approval", "development"}
	fourSupervisedRounds := slices.Repeat([]string{supervisedDefect, "FIX", "DONE"}, 4)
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
			"the review sends an unsound architecture back before tests are written", "task.js",
			[]string{"DONE", "TESTS", "NEEDS_FIX", "TESTS", "PASS"},
			[]string{"prepare", "architecture", "architecture-review", "architecture", "architecture-review", "tests"},
		},
		{
			"behaviour found by the architecture review goes to tests, also when the architect asked for none", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS_WITH_BEHAVIOUR", "DONE"},
			[]string{"prepare", "architecture", "architecture-review", "tests", "development"},
		},
		{
			"the review in supervised-task sends an unsound architecture back before owner approval", "supervised-task.js",
			[]string{"DONE", "DONE", unsound, "DONE", "architect=PASS,security-assessment=DONE"},
			[]string{"prepare", "architecture", "architecture-review", "architecture", "architecture-review", "approval"},
		},
		{
			"an architecture still unsound after four rounds goes to the owner", "task.js",
			slices.Concat([]string{"DONE", "TESTS"}, slices.Repeat([]string{"NEEDS_FIX", "TESTS"}, 4), []string{"NEEDS_FIX"}),
			slices.Concat([]string{"prepare", "architecture"}, slices.Repeat([]string{"architecture-review", "architecture"}, 4), []string{"architecture-review", "stuck"}),
		},
		{
			"a supervised architecture still unsound after four rounds goes to owner approval", "supervised-task.js",
			slices.Concat([]string{"DONE", "DONE"}, slices.Repeat([]string{unsound, "DONE"}, 4), []string{unsound}),
			slices.Concat([]string{"prepare", "architecture"}, slices.Repeat([]string{"architecture-review", "architecture"}, 4), []string{"architecture-review", "approval"}),
		},
		{
			"an architectural finding alone sends a supervised task to root-cause", "supervised-task.js",
			slices.Concat(toSupervisedDevelopment, []string{"task=PASS,tests=PASS,architecture=NEEDS_FIX,security-check=PASS"}),
			slices.Concat(supervisedDevelopmentSteps, []string{"review", "root-cause"}),
		},
		{
			"dropped review findings leave QA to do", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", defect, "PASS"},
			[]string{"prepare", "architecture", "architecture-review", "development", "review", "root-cause", "qa"},
		},
		{
			"architectural review findings route through root-cause to a new architecture", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", archDefect, "REARCHITECT"},
			[]string{"prepare", "architecture", "architecture-review", "development", "review", "root-cause", "architecture"},
		},
		{
			"dropped QA findings leave nothing to do before CI", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", defect, "PASS", "NEEDS_FIX", "PASS"},
			[]string{"prepare", "architecture", "architecture-review", "development", "review", "root-cause", "qa", "root-cause", "ci"},
		},
		{
			"a blocking finding left after four rounds of fixes goes to the owner", "task.js",
			slices.Concat(toDevelopment, fourRounds, []string{defect, "FIX", "NEEDS_DECISION"}),
			slices.Concat(developmentSteps, fourRoundsSteps, []string{"review", "root-cause", "open-findings", "stuck"}),
		},
		{
			"minor review findings left after four rounds of fixes go on to QA, also when QA saw an earlier round", "task.js",
			slices.Concat(toDevelopment, []string{"PASS,PASS,PASS", "NEEDS_FIX", "FIX", "DONE"}, fourRounds[3:], []string{defect, "FIX", "MINOR_ONLY"}),
			slices.Concat(developmentSteps, []string{"review", "qa", "root-cause", "development"}, fourRoundsSteps[3:], []string{"review", "root-cause", "open-findings", "qa"}),
		},
		{
			"minor QA findings left after four rounds of fixes go on to CI", "task.js",
			slices.Concat(toDevelopment, fourRounds, []string{"PASS,PASS,PASS", "NEEDS_FIX", "FIX", "MINOR_ONLY"}),
			slices.Concat(developmentSteps, fourRoundsSteps, []string{"review", "qa", "root-cause", "open-findings", "ci"}),
		},
		{
			"minor findings left after four corrections of the tests go on to QA", "task.js",
			slices.Concat(toDevelopment, slices.Repeat([]string{testDefect, "FIX_TESTS", "DONE", "DONE"}, 4), []string{testDefect, "FIX_TESTS", "MINOR_ONLY"}),
			slices.Concat(developmentSteps, slices.Repeat([]string{"review", "root-cause", "tests", "development"}, 4), []string{"review", "root-cause", "open-findings", "qa"}),
		},
		{
			"minor findings left after four new architectures go on to QA", "task.js",
			slices.Concat(toDevelopment, slices.Repeat([]string{defect, "REARCHITECT", "NO_TESTS", "PASS", "DONE"}, 4), []string{defect, "REARCHITECT", "MINOR_ONLY"}),
			slices.Concat(developmentSteps, slices.Repeat([]string{"review", "root-cause", "architecture", "architecture-review", "development"}, 4), []string{"review", "root-cause", "open-findings", "qa"}),
		},
		{
			"a supervised task with a blocking finding left goes to the owner", "supervised-task.js",
			slices.Concat(toSupervisedDevelopment, fourSupervisedRounds, []string{supervisedDefect, "FIX", "NEEDS_DECISION"}),
			slices.Concat(supervisedDevelopmentSteps, fourRoundsSteps, []string{"review", "root-cause", "open-findings", "stuck"}),
		},
		{
			"a supervised task with minor review findings left goes on to QA", "supervised-task.js",
			slices.Concat(toSupervisedDevelopment, fourSupervisedRounds, []string{supervisedDefect, "FIX", "MINOR_ONLY"}),
			slices.Concat(supervisedDevelopmentSteps, fourRoundsSteps, []string{"review", "root-cause", "open-findings", "qa"}),
		},
		{
			"a supervised task with minor QA findings left goes on to CI", "supervised-task.js",
			slices.Concat(toSupervisedDevelopment, fourSupervisedRounds, []string{"PASS,PASS,PASS,PASS", "NEEDS_FIX", "FIX", "MINOR_ONLY"}),
			slices.Concat(supervisedDevelopmentSteps, fourRoundsSteps, []string{"review", "qa", "root-cause", "open-findings", "ci"}),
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
