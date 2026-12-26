package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func writeBlockersWorkflow(t *testing.T, w env, name, program string, args ...string) {
	t.Helper()
	list, err := json.Marshal(args)
	require.NoError(t, err)
	writeTestdataWorkflow(t, w.repo, "blockers", name, "const PROGRAM = "+strconv.Quote(program)+";", "const ARGS = "+string(list)+";")
}

func TestABlockedTaskStartsWhenItsBlockersEnd(t *testing.T) {
	c := newCommandSpace(t)
	writeBlockersWorkflow(t, c.env, "blockers", c.helper, "-append", c.marker)
	startRun(t, c.env)
	c.must(t, "task", "create", "A", "--workflow", "blockers", "--reason", "first")
	c.must(t, "task", "create", "B", "--workflow", "blockers", "--reason", "second")
	require.Equal(t, 2, c.ran(t))

	c.must(t, "task", "create", "NEXT", "--workflow", "blockers", "--reason", "waits", "--blocked-by", "A")
	blocked := yamlMap(t, c.must(t, "task", "block", "NEXT", "--blocked-by", "B"))

	assert.Equal(t, 2, c.ran(t), "a blocked task runs no command")
	assert.Equal(t, "blocked", blocked["kind"])
	assert.NotContains(t, blocked, "step")
	assert.Equal(t, []any{
		map[string]any{"task": "A", "step": "work", "ended": false},
		map[string]any{"task": "B", "step": "work", "ended": false},
	}, blocked["blocked-by"])
	var list []map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(c.must(t, "task", "list")), &list))
	assert.Equal(t, map[string]any{
		"task": "NEXT", "workflow": "blockers", "reason": "waits", "kind": "blocked", "blocked-by": []any{"A", "B"},
	}, list[2])

	c.finish(t, "A")
	c.refused(t, "blocked by B", "task", "advance", "NEXT")
	c.refused(t, "blocks NEXT", "task", "delete", "B")
	c.finish(t, "B")
	started := yamlMap(t, c.must(t, "task", "advance", "NEXT"))

	assert.Equal(t, 3, c.ran(t))
	assert.Equal(t, "work", started["step"])
	assert.Equal(t, []any{
		map[string]any{"task": "A", "step": "done", "ended": true},
		map[string]any{"task": "B", "step": "done", "ended": true},
	}, started["blocked-by"])
	assert.Equal(t, started["blocked-by"], yamlMap(t, c.must(t, "task", "show", "NEXT"))["blocked-by"])
}

func TestABlockerAddedWhileTheStartStepRunsKeepsTheTaskBlocked(t *testing.T) {
	w := workspace(t, "", "allowed-programs: ["+strconv.Quote(lgtm)+"]\n")
	writeBlockersWorkflow(t, w, "blockers", lgtm, "--version")
	writeBlockersWorkflow(t, w, "blocks-itself", lgtm, "task", "block", "NEXT", "--blocked-by", "LATE")
	startRun(t, w)
	w.must(t, "task", "create", "DONE", "--workflow", "blockers", "--reason", "ends")
	w.finish(t, "DONE")
	w.must(t, "task", "create", "LATE", "--workflow", "blockers", "--reason", "comes late")
	w.must(t, "task", "create", "NEXT", "--workflow", "blocks-itself", "--reason", "waits", "--blocked-by", "DONE")

	w.refused(t, "blocked by LATE", "task", "advance", "NEXT")

	assert.Equal(t, "blocked", showTask(t, w, "NEXT").Kind)
}

func TestATaskWithBrokenSettingsCanBeDeleted(t *testing.T) {
	w := workspace(t, "", "allowed-programs: ["+strconv.Quote(lgtm)+"]\n")
	writeBlockersWorkflow(t, w, "blockers", lgtm, "--version")
	startRun(t, w)
	w.must(t, "task", "create", "T", "--workflow", "blockers", "--reason", "broken")
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("harnesses:\n  dev: no-such-harness\n"), 0o644))

	w.must(t, "task", "delete", "T")

	w.refused(t, "does not exist", "task", "show", "T")
}
