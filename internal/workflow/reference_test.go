package workflow_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/workflow"
)

func TestTheReferenceWorkflowsRouteByWhereTheTaskCameFrom(t *testing.T) {
	const defect = "task=NEEDS_FIX,tests=PASS"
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
			"the owner gets the task after four rounds of fixes", "task.js",
			[]string{"DONE", "NO_TESTS", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX", "DONE", defect, "FIX"},
			[]string{"prepare", "design", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "development", "review", "root-cause", "stuck"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap, err := workflow.BuildDir(context.Background(), filepath.Join("..", "..", "skills", "setup-lgtm", "workflows"), tc.file)
			require.NoError(t, err)
			res, err := workflow.Walk(context.Background(), snap, walkInputs(t, tc.inputs...))
			require.NoError(t, err)
			var steps []string
			for _, s := range res.Steps {
				steps = append(steps, s.Step)
			}
			assert.Equal(t, tc.steps, steps)
		})
	}
}

func TestTheReferenceCopyOfTheSDKTypesIsTheEmbeddedOne(t *testing.T) {
	embedded, err := os.ReadFile(filepath.Join("sdk", "lgtm.d.ts"))
	require.NoError(t, err)
	reference, err := os.ReadFile(filepath.Join("..", "..", "skills", "setup-lgtm", "workflows", "lgtm.d.ts"))
	require.NoError(t, err)
	assert.Equal(t, string(embedded), string(reference))
}
