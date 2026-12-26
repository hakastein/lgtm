package pipeline_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
)

func TestCheckNamesEverythingARunWouldMiss(t *testing.T) {
	e := pipeline.Env{ID: "CHECK", Repo: t.TempDir(), Snap: workflowOf(t, "lacking.js"), Settings: &settings.Settings{
		Models: models("dev: opus; lacking/collide/dev: x, x.md; helper: opus"),
	}}
	e.Snap.Name = "lacking"

	findings := e.Check(context.Background())

	want := []struct {
		level       pipeline.Level
		place, what string
	}{
		{pipeline.Warn, "workflow.lacking", "work → work"},
		{pipeline.Fail, "lacking.work.dev", "no-soul.md"},
		{pipeline.Fail, "lacking.work.dev", "no-file.md"},
		{pipeline.Fail, "lacking.work.dev", "no-skill"},
		{pipeline.Fail, "lacking.work.helper", "refused-in-helper"},
		{pipeline.Fail, "lacking.approve", "refused-at-gate"},
		{pipeline.Fail, "lacking.modelless.nobody", "models.nobody"},
		{pipeline.Skip, "lacking.dynamic.dev", "reports"},
		{pipeline.Fail, "lacking.collide", "x.md"},
	}
	require.Len(t, findings, len(want), findings)
	for i, w := range want {
		assert.Equal(t, w.level, findings[i].Level, findings[i])
		assert.True(t, strings.HasPrefix(findings[i].Text, w.place+": "), findings[i])
		assert.Contains(t, findings[i].Text, w.what)
	}
}

func TestCheckFindsNothingInAWorkflowThatCanRun(t *testing.T) {
	e := featureEnv(t)
	assert.Empty(t, e.Check(context.Background()))
}

func TestCheckLooksForAProgramInTheWorktreeTheRunWillUse(t *testing.T) {
	e := featureEnv(t)
	e.Snap = workflowOf(t, "worktree.js")
	e.Settings.AllowedPrograms = []string{"./check.sh"}
	require.Len(t, e.Check(context.Background()), 1)

	tree := filepath.Join(e.Repo, "tree")
	require.NoError(t, os.Mkdir(tree, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tree, "check.sh"), []byte("not a program"), 0o755))
	assert.Empty(t, e.Check(context.Background()))
}
