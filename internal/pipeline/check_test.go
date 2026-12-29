package pipeline_test

import (
	"context"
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

	findings, _ := e.Check(context.Background())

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
		{pipeline.Skip, "lacking.dynamic.nobody", "reports"},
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
	findings, _ := e.Check(context.Background())
	assert.Empty(t, findings)
}

func TestCheckLooksForAProgramInTheWorktreeTheRunWillUse(t *testing.T) {
	e := featureEnv(t)
	e.Snap = workflowOf(t, "worktree.js")
	e.Settings.AllowedPrograms = []string{"git", "./check"}
	findings, _ := e.Check(context.Background())
	require.Len(t, findings, 1)

	writeCheckScript(t, filepath.Join(e.Repo, "tree"))
	findings, _ = e.Check(context.Background())
	assert.Empty(t, findings)
}

func TestCheckResolvesWhoPerformsEverySlotAndHelper(t *testing.T) {
	e := pipeline.Env{ID: "CHECK", Repo: t.TempDir(), Snap: workflowOf(t, "performers.js"), Settings: &settings.Settings{
		Models:    models("default: opus high; writer: sonnet; review/spec: neon low, neon high"),
		Harnesses: map[string]string{"reviewer": "antigravity", "performers/review/standards": "codex"},
	}}
	e.Snap.Name = "performers"

	for name, orchestrator := range map[string]string{"in a session": "claude", "outside a session": ""} {
		t.Run(name, func(t *testing.T) {
			e.Orchestrator = orchestrator

			_, performers := e.Check(context.Background())

			assert.Equal(t, []pipeline.Performer{
				{At: "performers.build.developer", Harness: orchestrator, Model: settings.Model{Name: "opus", Effort: "high"}},
				{At: "performers.review.standards", Harness: "codex", Model: settings.Model{Name: "opus", Effort: "high"}},
				{At: "performers.review.writer", Harness: orchestrator, Model: settings.Model{Name: "sonnet"}},
				{At: "performers.review.spec", Harness: "antigravity", Model: settings.Model{Name: "neon", Effort: "low"}},
				{At: "performers.review.spec", Harness: "antigravity", Model: settings.Model{Name: "neon", Effort: "high"}},
			}, performers)
		})
	}
}
