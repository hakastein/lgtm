package pipeline_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func TestTheReferenceWorkflowsRouteByWhereTheTaskCameFrom(t *testing.T) {
	const (
		defect     = "task=NEEDS_FIX,tests=PASS,architecture=PASS"
		archDefect = "task=PASS,tests=PASS,architecture=NEEDS_FIX"
	)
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
			"design review sends an unsound design back before tests are written", "task.js",
			[]string{"DONE", "TESTS", "NEEDS_FIX", "TESTS", "PASS"},
			[]string{"prepare", "design", "design-review", "design", "design-review", "tests"},
		},
		{
			"design review in supervised-task sends an unsound design back before owner approval", "supervised-task.js",
			[]string{"DONE", "DONE", "architecture=NEEDS_FIX,lead=DONE,security-assessment=DONE", "DONE", "architecture=PASS,lead=DONE,security-assessment=DONE"},
			[]string{"prepare", "design", "design-review", "design", "design-review", "approval"},
		},
		{
			"dropped review findings leave QA to do", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", defect, "PASS"},
			[]string{"prepare", "design", "design-review", "development", "review", "root-cause", "qa"},
		},
		{
			"architectural review findings route through root-cause to redesign", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", archDefect, "REDESIGN"},
			[]string{"prepare", "design", "design-review", "development", "review", "root-cause", "design"},
		},
		{
			"dropped QA findings leave nothing to do before CI", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", defect, "PASS", "NEEDS_FIX", "PASS"},
			[]string{"prepare", "design", "design-review", "development", "review", "root-cause", "qa", "root-cause", "ci"},
		},
		{
			"minor-only open findings proceed to QA after four rounds of fixes", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "MINOR_ONLY"},
			[]string{"prepare", "design", "design-review", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "open-findings", "qa"},
		},
		{
			"the owner gets the task after four rounds of fixes when a blocking finding remains", "task.js",
			[]string{"DONE", "NO_TESTS", "PASS", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "NEEDS_DECISION"},
			[]string{"prepare", "design", "design-review", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "open-findings", "stuck"},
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
