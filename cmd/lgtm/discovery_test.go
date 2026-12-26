package main_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const minimalWorkflow = `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "%s";
exports.workflow = () => {
  const wf = new Workflow("%s");
  wf.addStep("work", new Step(dev.slot("work it").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`

func minimal(name, description string) string {
	return fmt.Sprintf(minimalWorkflow, description, name)
}

func writePersonalWorkflow(t *testing.T, w env, name, src string) string {
	t.Helper()
	path := filepath.Join(w.home, ".lgtm", "workflows", name+".js")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	return path
}

func TestWorkflowFromThePersonalDirectoryRunsInAnyRepository(t *testing.T) {
	w := workspace(t, "", "")
	writePersonalWorkflow(t, w, "base", minimal("base", "a base workflow kept in the home directory"))

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "base", "--reason", "personal workflow")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow: base")
	assert.Contains(t, out, "step: work")
}

func TestOutsideGitBelowTheHomeDirectoryTheRunIsNotTheHomeDirectorys(t *testing.T) {
	w := workspace(t, "", "")
	writePersonalWorkflow(t, w, "task", minimal("task", "personal task"))
	home, err := filepath.EvalSymlinks(w.home)
	require.NoError(t, err)
	dir := filepath.Join(home, "proj", "sub")
	require.NoError(t, os.MkdirAll(dir, 0o755))

	// Listed before the run starts: run start gives dir an .lgtm of its own.
	out, err := w.run(dir, "workflow", "list")
	require.NoError(t, err, out)
	var rows []struct {
		Name        string `yaml:"name"`
		Source      string `yaml:"source"`
		Description string `yaml:"description"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &rows), out)
	require.Len(t, rows, 1, out)
	assert.Equal(t, "task", rows[0].Name)
	assert.Equal(t, "personal", rows[0].Source)
	assert.Equal(t, "personal task", rows[0].Description)

	out, err = w.run(dir, "run", "start")
	require.NoError(t, err, out)
	var started struct {
		Run string `yaml:"run"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &started), out)
	assert.Equal(t, dir, started.Run)
	assert.FileExists(t, filepath.Join(dir, ".lgtm", ".gitignore"))
	assert.NoFileExists(t, filepath.Join(home, ".lgtm", ".gitignore"))
}

func TestValuesOfATaskHoldFromItsStartStepOn(t *testing.T) {
	w := workspace(t, "", "")
	writeTestdataWorkflow(t, w.repo, "demo", "demo")
	startRun(t, w)

	created := decodeView(t, w.must(t, "task", "create", "T-1", "--workflow", "demo", "--reason", "values", "--set", "models.dev=[neon]"))

	assert.Equal(t, "neon", created.Launches[0].Model)
	assert.Equal(t, created, showTask(t, w, "T-1"))
}

func TestConfigSetAndUnsetChangeWhatConfigPrints(t *testing.T) {
	w := workspace(t, "", "")
	startRun(t, w)
	w.must(t, "config", "set", "models.reviewer=[{model: opus, effort: high}, neon]")

	out := w.must(t, "config")

	assert.Equal(t, []any{map[string]any{"model": "opus", "effort": "high"}, "neon"}, yamlMap(t, out)["models"].(map[string]any)["reviewer"])
	assert.True(t, strings.HasPrefix(out, "# Layers (in merge order):\n#   "+filepath.Join(w.home, ".lgtm", "lgtm.yaml")+
		"\n#   "+filepath.Join(w.repo, "lgtm.yaml")+"\n#   run\n\n"), out)

	w.must(t, "config", "unset", "models.reviewer")

	assert.NotContains(t, yamlMap(t, w.must(t, "config"))["models"], "reviewer")
}
