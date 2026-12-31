package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

type commandSpace struct {
	env
	helper string
	marker string
}

func newCommandSpace(t *testing.T, allowed ...string) commandSpace {
	t.Helper()
	helper := buildTestCmd(t)
	names := []string{strconv.Quote(helper)}
	for _, a := range allowed {
		names = append(names, strconv.Quote(a))
	}
	w := workspace(t, "", "allowed-programs: ["+strings.Join(names, ", ")+"]\n")
	return commandSpace{env: w, helper: helper, marker: filepath.Join(t.TempDir(), "marker")}
}

func (c commandSpace) ran(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(c.marker)
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return strings.Count(string(data), "ran")
}

func decodeView(t *testing.T, out string) parsedTaskView {
	t.Helper()
	var v parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &v), out)
	return v
}

func writeCommandsWorkflow(t *testing.T, w env, program string, args ...string) {
	t.Helper()
	list, err := json.Marshal(append([]string{}, args...))
	require.NoError(t, err)
	writeTestdataWorkflow(t, w.repo, "commands", "commands", "const PROGRAM = "+strconv.Quote(program)+";", "const ARGS = "+string(list)+";")
}

func (e env) verifyOutput() string {
	return filepath.Join(e.repo, ".lgtm", "tasks", "T-1", "commands", "verify", "1-1.yaml")
}

func (e env) toVerify(t *testing.T) parsedTaskView {
	t.Helper()
	startRun(t, e)
	e.must(t, "task", "create", "T-1", "--workflow", "commands", "--reason", "commands")
	e.must(t, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
	return decodeView(t, e.must(t, "task", "advance", "T-1"))
}

func TestTheOutputOfACommandGoesToTheLaunchAndTheGateOfItsStep(t *testing.T) {
	c := newCommandSpace(t)
	writeCommandsWorkflow(t, c.env, c.helper, "-out", "judge me", "-exit", "3", "-append", c.marker)

	verify := c.toVerify(t)

	require.Len(t, verify.Launches, 1)
	output := c.verifyOutput()
	assert.Contains(t, readFile(t, verify.Launches[0].Brief), output)
	log := readCommandLog(t, output)
	assert.Equal(t, "judge me", log.Stdout)
	assert.Equal(t, 3, *log.ExitCode)
	assert.Empty(t, verify.Unfinished, "a non-zero exit code is a result")
	assert.Equal(t, verify, showTask(t, c.env, "T-1"))
	var relaunched parsedLaunch
	require.NoError(t, yaml.Unmarshal([]byte(c.must(t, "task", "relaunch", "T-1", "verifier")), &relaunched))
	assert.Contains(t, readFile(t, relaunched.Brief), output)
	assert.Equal(t, 1, c.ran(t), "only entering the step runs its command")

	c.must(t, "task", "report", "T-1", "verifier", "PASS", "--file", writeAnswerFile(t, "good\n"))
	assert.Len(t, decodeView(t, c.must(t, "task", "advance", "T-1")).Commands, 1)
	assert.Equal(t, 2, c.ran(t))
}

func TestTheTaskStandsOnTheStepWhileItsCommandsRun(t *testing.T) {
	w := workspace(t, "", "allowed-programs: ["+strconv.Quote(lgtm)+"]\n")
	writeCommandsWorkflow(t, w, lgtm, "task", "show", "T-1")

	verify := w.toVerify(t)

	during := decodeView(t, readCommandLog(t, w.verifyOutput()).Stdout)
	assert.Equal(t, "verify", during.Step)
	require.Len(t, during.Unfinished, 1)
	assert.Equal(t, w.verifyOutput(), during.Unfinished[0].File)
	assert.Equal(t, lgtm, during.Unfinished[0].Program)
	assert.Empty(t, verify.Unfinished)
}

func TestACommandThatCouldNotRunLeavesTheTaskOnTheNewStep(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "broken.exe")
	require.NoError(t, os.WriteFile(broken, []byte("not a program"), 0o755))
	w := workspace(t, "", "allowed-programs: ["+strconv.Quote(broken)+"]\n")
	writeCommandsWorkflow(t, w, broken)

	verify := w.toVerify(t)

	assert.Equal(t, "verify", verify.Step)
	require.Len(t, verify.Unfinished, 1)
	assert.NotEmpty(t, verify.Unfinished[0].Error)
	w.must(t, "task", "report", "T-1", "verifier", "PASS", "--file", writeAnswerFile(t, "ran it by hand\n"))
	assert.Equal(t, "approve", decodeView(t, w.must(t, "task", "advance", "T-1")).Step)
}

func TestARefusedStepIsNotEnteredAndRunsNothing(t *testing.T) {
	c := newCommandSpace(t)
	writeCommandsWorkflow(t, c.env, c.helper, "-append", c.marker)
	local := func(body string) {
		require.NoError(t, os.WriteFile(filepath.Join(c.repo, "lgtm.local.yaml"), []byte(body), 0o644))
	}
	require.NoError(t, os.Remove(filepath.Join(c.home, ".lgtm", "lgtm.yaml")))
	allowed := "allowed-programs: [" + strconv.Quote(c.helper) + "]\n"
	startRun(t, c.env)

	local(allowed)
	c.refused(t, "no models configured", "task", "create", "T-1", "--workflow", "commands", "--reason", "refused")
	c.refused(t, "does not exist", "task", "show", "T-1")

	local(allowed + "models: {dev: [m]}\n")
	c.must(t, "task", "create", "T-1", "--workflow", "commands", "--reason", "refused")
	c.must(t, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
	c.refused(t, "verifier", "task", "advance", "T-1")
	local("models: {default: [m]}\n")
	c.refused(t, "allowed-programs", "task", "advance", "T-1")
	assert.Equal(t, "work", showTask(t, c.env, "T-1").Step)
	assert.Zero(t, c.ran(t))

	local(allowed + "models: {default: [m]}\n")
	assert.Equal(t, "verify", decodeView(t, c.must(t, "task", "advance", "T-1")).Step)
	assert.Equal(t, 1, c.ran(t))
}

func TestWorkflowWalkPrintsTheStepsAndWritesNothing(t *testing.T) {
	c := newCommandSpace(t)
	writeCommandsWorkflow(t, c.env, c.helper, "-append", c.marker)

	walked := yamlMap(t, c.must(t, "workflow", "walk", "commands", "DONE", "PASS", "PASS"))

	assert.Equal(t, "done", walked["exit"])
	assert.Len(t, walked["steps"], 3)
	assert.Zero(t, c.ran(t))
	assert.NoDirExists(t, filepath.Join(c.repo, ".lgtm", "tasks"))
	c.refused(t, "not declared", "workflow", "walk", "commands", "TYPO")
}
