package pipeline_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

func buildWorkflow(t *testing.T, src string) *workflow.Snapshot {
	t.Helper()
	snap, err := workflow.Build(context.Background(), fstest.MapFS{"wf.js": {Data: []byte(src)}}, "wf.js")
	require.NoError(t, err)
	return snap
}

func workflowOf(t *testing.T, file string) *workflow.Snapshot {
	t.Helper()
	snap, err := workflow.BuildDir(context.Background(), "testdata", file)
	require.NoError(t, err)
	return snap
}

func models(spec string) map[string][]settings.Model {
	out := map[string][]settings.Model{}
	for _, entry := range strings.Split(spec, "; ") {
		selector, list, _ := strings.Cut(entry, ": ")
		for _, m := range strings.Split(list, ", ") {
			name, effort, _ := strings.Cut(m, " ")
			out[selector] = append(out[selector], settings.Model{Name: name, Effort: effort})
		}
	}
	return out
}

func featureEnv(t *testing.T) pipeline.Env {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	return pipeline.Env{
		ID: "T", Repo: t.TempDir(), Snap: workflowOf(t, "feature.js"),
		Settings: &settings.Settings{Models: models("default: opus"), AllowedPrograms: []string{"git"}},
	}
}

func start(t *testing.T, e pipeline.Env) *pipeline.Task {
	t.Helper()
	task := &pipeline.Task{Workflow: "feature", Reason: "a reason"}
	_, err := e.Start(context.Background(), task, time.Now())
	require.NoError(t, err)
	return task
}

func report(t *testing.T, e pipeline.Env, task *pipeline.Task, slot, model, outcome string) pipeline.LaunchReport {
	t.Helper()
	r, err := e.Report(context.Background(), task, pipeline.Report{Slot: slot, Model: model, Outcome: outcome}, time.Now())
	require.NoError(t, err)
	return r
}

func advance(t *testing.T, e pipeline.Env, task *pipeline.Task, event string) pipeline.StepCommands {
	t.Helper()
	cmds, err := e.Advance(context.Background(), task, pipeline.Decision{Event: event}, nil, time.Now())
	require.NoError(t, err)
	return cmds
}

func launches(t *testing.T, e pipeline.Env, task *pipeline.Task) []pipeline.Launch {
	t.Helper()
	list, err := e.Launches(task)
	require.NoError(t, err)
	return list
}

func underTasks(t *testing.T, e pipeline.Env, path string) string {
	t.Helper()
	rel, err := filepath.Rel(filepath.Join(e.Repo, ".lgtm", "tasks", e.ID), path)
	require.NoError(t, err)
	return filepath.ToSlash(rel)
}

// writeCheckScript puts ./check into dir, as a batch file too: Windows finds a program by its extension.
func writeCheckScript(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "check"), []byte("#!/bin/sh\necho checked\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "check.bat"), []byte("@echo checked\r\n"), 0o755))
}
