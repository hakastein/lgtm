package main_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
	_ "modernc.org/sqlite"

	"github.com/hakastein/lgtm/internal/report"
)

type parsedBlocker struct {
	Task  string  `yaml:"task"`
	Step  *string `yaml:"step"`
	Ended *bool   `yaml:"ended"`
}

type parsedBlockedTaskView struct {
	Task      string          `yaml:"task"`
	Workflow  string          `yaml:"workflow"`
	Reason    string          `yaml:"reason"`
	Step      *string         `yaml:"step"`
	Round     int             `yaml:"round"`
	Kind      string          `yaml:"kind"`
	Worktree  string          `yaml:"worktree"`
	Launches  []parsedLaunch  `yaml:"launches"`
	BlockedBy []parsedBlocker `yaml:"blocked-by"`
}

type parsedTaskListRow struct {
	Task      string   `yaml:"task"`
	Workflow  string   `yaml:"workflow"`
	Reason    string   `yaml:"reason"`
	Step      *string  `yaml:"step"`
	Round     int      `yaml:"round"`
	Kind      string   `yaml:"kind"`
	BlockedBy []string `yaml:"blocked-by"`
}

func decodeBlockedView(t *testing.T, out string) parsedBlockedTaskView {
	t.Helper()
	var v parsedBlockedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &v), out)
	return v
}

func listTaskRows(t *testing.T, w env) map[string]parsedTaskListRow {
	t.Helper()
	stdout, stderr, err := w.runSplit(w.repo, "task", "list")
	require.NoError(t, err, stdout+stderr)
	var rows []parsedTaskListRow
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &rows), stdout)
	byID := make(map[string]parsedTaskListRow, len(rows))
	for _, r := range rows {
		byID[r.Task] = r
	}
	return byID
}

func showBlockedView(t *testing.T, w env, id string) parsedBlockedTaskView {
	t.Helper()
	stdout, stderr, err := w.runSplit(w.repo, "task", "show", id)
	require.NoError(t, err, stdout+stderr)
	return decodeBlockedView(t, stdout)
}

func assertBlockerEntry(t *testing.T, got parsedBlocker, wantTask string, wantStep *string, wantEnded bool) {
	t.Helper()
	assert.Equal(t, wantTask, got.Task)
	if wantStep == nil {
		assert.Nil(t, got.Step, "unstarted blocker %s must omit step", wantTask)
	} else {
		require.NotNil(t, got.Step, "blocker %s must include step", wantTask)
		assert.Equal(t, *wantStep, *got.Step)
	}
	require.NotNil(t, got.Ended, "blocker %s must always serialize ended (no omitempty)", wantTask)
	assert.Equal(t, wantEnded, *got.Ended)
}

func strPtr(s string) *string { return &s }

func blockersWorkflow(c commandSpace) string {
	return c.js() + `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-out", "started", "-append", MARKER]));
const rev = new Role("dev");
exports.description = "Two-step workflow with start-step command and two exits";
exports.workflow = () => {
  const wf = new Workflow("blockers");
  wf.setWorktree(".wt/{id}");
  wf.addStep("work", new Step(
    dev.slot("do work")
      .addOutcome("NEXT", "to review")
      .addOutcome("DONE", "finished")
      .addOutcome("ABANDON", "dropped")
  ));
  wf.addStep("review", new Step(
    rev.slot("review work")
      .addOutcome("DONE", "finished")
      .addOutcome("ABANDON", "dropped")
  ));
  wf.addExit("done");
  wf.addExit("abandoned");
  wf.setStartStep("work");
  wf.addTransition("work", "review", "NEXT");
  wf.addTransition("work", "done", "DONE");
  wf.addTransition("work", "abandoned", "ABANDON");
  wf.addTransition("review", "done", "DONE");
  wf.addTransition("review", "abandoned", "ABANDON");
  return wf;
};
`
}

func finishTask(t *testing.T, w env, id, outcome string) {
	t.Helper()
	out, err := w.run(w.repo, "task", "report", id, "dev", outcome, "--file", writeAnswerFile(t, outcome+"\n"))
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "advance", id)
	require.NoError(t, err, out)
}

func fetchReport(t *testing.T, w env) report.Report {
	t.Helper()
	cmd := w.cmd(w.repo, "report")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start())
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}
	defer stop()

	type lineResult struct {
		line string
		err  error
	}
	ch := make(chan lineResult, 1)
	go func() {
		line, err := bufio.NewReader(stdout).ReadString('\n')
		ch <- lineResult{line: line, err: err}
	}()

	var baseURL string
	select {
	case res := <-ch:
		if res.err != nil {
			stop()
			require.NoError(t, res.err, "lgtm report exited without printing URL; stderr=%s", stderr.String())
		}
		baseURL = strings.TrimSpace(res.line)
	case <-time.After(10 * time.Second):
		stop()
		<-ch
		require.Failf(t, "timed out waiting for lgtm report URL", "stderr=%s", stderr.String())
	}
	require.True(t, strings.HasPrefix(baseURL, "http://127.0.0.1:"), "unexpected report URL %q", baseURL)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(strings.TrimRight(baseURL, "/") + "/api/report")
	if err != nil {
		stop()
		require.NoError(t, err, "stderr=%s", stderr.String())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	var rep report.Report
	require.NoError(t, json.Unmarshal(body, &rep), string(body))
	return rep
}

type cliResult struct {
	out string
	err error
}

func startCLI(t *testing.T, w env, cleanupBeforeKill func(), args ...string) <-chan cliResult {
	t.Helper()
	cmd := w.cmd(w.repo, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	require.NoError(t, cmd.Start())
	ch := make(chan cliResult, 1)
	done := make(chan struct{})
	go func() {
		err := cmd.Wait()
		ch <- cliResult{out: buf.String(), err: err}
		close(done)
	}()
	t.Cleanup(func() {
		if cleanupBeforeKill != nil {
			cleanupBeforeKill()
		}
		select {
		case <-done:
		default:
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-done
		}
	})
	return ch
}

func TestTaskBlockersChainAndDiamondLifecycleAndNoEarlyExecution(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "blockers", blockersWorkflow(c))
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "TASK-A", "--workflow", "blockers", "--reason", "root")
	require.NoError(t, err, out)
	assert.Equal(t, 1, c.ran(t))
	aView := decodeBlockedView(t, out)
	require.NotNil(t, aView.Step)
	assert.Equal(t, "work", *aView.Step)
	assert.Empty(t, aView.BlockedBy)

	// Diamond TASK-A <- {TASK-B, TASK-C} <- TASK-D, followed by chain TASK-D <- TASK-E.
	bOut, err := c.run(c.repo, "task", "create", "TASK-B", "--workflow", "blockers", "--reason", "branch B", "--blocked-by", "TASK-A")
	require.NoError(t, err, bOut)
	cOut, err := c.run(c.repo, "task", "create", "TASK-C", "--workflow", "blockers", "--reason", "branch C", "--blocked-by", "TASK-A")
	require.NoError(t, err, cOut)
	dOut, err := c.run(c.repo, "task", "create", "TASK-D", "--workflow", "blockers", "--reason", "diamond join",
		"--blocked-by", "TASK-C", "--blocked-by", "TASK-B", "--blocked-by", "TASK-C")
	require.NoError(t, err, dOut)
	eOut, err := c.run(c.repo, "task", "create", "TASK-E", "--workflow", "blockers", "--reason", "chain tail", "--blocked-by", "TASK-D")
	require.NoError(t, err, eOut)

	assert.Equal(t, 1, c.ran(t), "creating blocked tasks must not run start-step commands")
	for _, id := range []string{"TASK-B", "TASK-C", "TASK-D", "TASK-E"} {
		assert.NoDirExists(t, filepath.Join(c.repo, ".lgtm", "tasks", id, "briefs"))
		assert.NoDirExists(t, filepath.Join(c.repo, ".lgtm", "tasks", id, "commands"))
	}

	bView := decodeBlockedView(t, bOut)
	assert.Equal(t, "blocked", bView.Kind)
	assert.Nil(t, bView.Step, "blocked task must omit step")
	assert.Zero(t, bView.Round)
	assert.Empty(t, bView.Launches)
	assert.Empty(t, bView.Worktree)
	require.Len(t, bView.BlockedBy, 1)
	assertBlockerEntry(t, bView.BlockedBy[0], "TASK-A", strPtr("work"), false)

	cView := decodeBlockedView(t, cOut)
	assert.Equal(t, "blocked", cView.Kind)
	assert.Nil(t, cView.Step)
	require.Len(t, cView.BlockedBy, 1)
	assertBlockerEntry(t, cView.BlockedBy[0], "TASK-A", strPtr("work"), false)

	dView := decodeBlockedView(t, dOut)
	assert.Equal(t, "blocked", dView.Kind)
	assert.Nil(t, dView.Step)
	require.Len(t, dView.BlockedBy, 2)
	assertBlockerEntry(t, dView.BlockedBy[0], "TASK-B", nil, false)
	assertBlockerEntry(t, dView.BlockedBy[1], "TASK-C", nil, false)

	eView := decodeBlockedView(t, eOut)
	assert.Equal(t, "blocked", eView.Kind)
	assert.Nil(t, eView.Step)
	require.Len(t, eView.BlockedBy, 1)
	assertBlockerEntry(t, eView.BlockedBy[0], "TASK-D", nil, false)

	shownD := showBlockedView(t, c.env, "TASK-D")
	assert.Equal(t, "blocked", shownD.Kind)
	assert.Nil(t, shownD.Step)
	require.Len(t, shownD.BlockedBy, 2)
	assertBlockerEntry(t, shownD.BlockedBy[0], "TASK-B", nil, false)
	assertBlockerEntry(t, shownD.BlockedBy[1], "TASK-C", nil, false)

	listed := listTaskRows(t, c.env)
	require.Len(t, listed, 5)
	require.NotNil(t, listed["TASK-A"].Step)
	assert.Equal(t, "work", *listed["TASK-A"].Step)
	assert.Empty(t, listed["TASK-A"].Kind)
	assert.Empty(t, listed["TASK-A"].BlockedBy)

	assert.Equal(t, "blocked", listed["TASK-B"].Kind)
	assert.Nil(t, listed["TASK-B"].Step)
	assert.Equal(t, []string{"TASK-A"}, listed["TASK-B"].BlockedBy)

	assert.Equal(t, "blocked", listed["TASK-C"].Kind)
	assert.Nil(t, listed["TASK-C"].Step)
	assert.Equal(t, []string{"TASK-A"}, listed["TASK-C"].BlockedBy)

	assert.Equal(t, "blocked", listed["TASK-D"].Kind)
	assert.Nil(t, listed["TASK-D"].Step)
	assert.Equal(t, []string{"TASK-B", "TASK-C"}, listed["TASK-D"].BlockedBy)

	assert.Equal(t, "blocked", listed["TASK-E"].Kind)
	assert.Nil(t, listed["TASK-E"].Step)
	assert.Equal(t, []string{"TASK-D"}, listed["TASK-E"].BlockedBy)

	out, err = c.run(c.repo, "task", "advance", "TASK-B")
	require.Error(t, err, out)
	assert.Contains(t, out, "TASK-A")
	assert.Contains(t, out, "work")
	assert.Equal(t, "blocked", showBlockedView(t, c.env, "TASK-B").Kind)

	out, err = c.run(c.repo, "task", "advance", "TASK-D")
	require.Error(t, err, out)
	assert.Contains(t, out, "TASK-B")
	assert.Contains(t, out, "TASK-C")
	assert.Contains(t, strings.ToLower(out), "blocked")

	out, err = c.run(c.repo, "task", "advance", "TASK-B", "DONE")
	require.Error(t, err, out)

	out, err = c.run(c.repo, "task", "report", "TASK-B", "dev", "DONE", "--file", writeAnswerFile(t, "early\n"))
	require.Error(t, err, out)
	assert.Contains(t, strings.ToLower(out), "blocked")
	assert.NotContains(t, out, `exit ""`)

	out, err = c.run(c.repo, "task", "relaunch", "TASK-B", "dev")
	require.Error(t, err, out)
	assert.Contains(t, strings.ToLower(out), "blocked")
	assert.NotContains(t, out, `exit ""`)

	finishTask(t, c.env, "TASK-A", "DONE")
	bReady := showBlockedView(t, c.env, "TASK-B")
	assert.Equal(t, "blocked", bReady.Kind)
	assert.Nil(t, bReady.Step)
	require.Len(t, bReady.BlockedBy, 1)
	assertBlockerEntry(t, bReady.BlockedBy[0], "TASK-A", strPtr("done"), true)
	assert.Equal(t, 1, c.ran(t), "finishing TASK-A must not auto-start TASK-B or TASK-C")

	bAdvOut, err := c.run(c.repo, "task", "advance", "TASK-B")
	require.NoError(t, err, bAdvOut)
	assert.Equal(t, 2, c.ran(t))
	bStarted := decodeBlockedView(t, bAdvOut)
	require.NotNil(t, bStarted.Step)
	assert.Equal(t, "work", *bStarted.Step)
	assert.Equal(t, "agent", bStarted.Kind)
	assert.Len(t, bStarted.Launches, 1)
	require.Len(t, bStarted.BlockedBy, 1)
	assertBlockerEntry(t, bStarted.BlockedBy[0], "TASK-A", strPtr("done"), true)

	bShown := showBlockedView(t, c.env, "TASK-B")
	require.Len(t, bShown.BlockedBy, 1)
	assertBlockerEntry(t, bShown.BlockedBy[0], "TASK-A", strPtr("done"), true)
	listedAfterB := listTaskRows(t, c.env)
	require.NotNil(t, listedAfterB["TASK-B"].Step)
	assert.Equal(t, "work", *listedAfterB["TASK-B"].Step)
	assert.Equal(t, []string{"TASK-A"}, listedAfterB["TASK-B"].BlockedBy)

	cAdvOut, err := c.run(c.repo, "task", "advance", "TASK-C")
	require.NoError(t, err, cAdvOut)
	assert.Equal(t, 3, c.ran(t))
	cStarted := decodeBlockedView(t, cAdvOut)
	require.NotNil(t, cStarted.Step)
	assert.Equal(t, "work", *cStarted.Step)
	require.Len(t, cStarted.BlockedBy, 1)
	assertBlockerEntry(t, cStarted.BlockedBy[0], "TASK-A", strPtr("done"), true)

	// Move TASK-B to a second active step so task show TASK-D proves it reads live step rather than StartStep.
	finishTask(t, c.env, "TASK-B", "NEXT")
	dWhileBInReview := showBlockedView(t, c.env, "TASK-D")
	require.Len(t, dWhileBInReview.BlockedBy, 2)
	assertBlockerEntry(t, dWhileBInReview.BlockedBy[0], "TASK-B", strPtr("review"), false)
	assertBlockerEntry(t, dWhileBInReview.BlockedBy[1], "TASK-C", strPtr("work"), false)

	// Finish the later-sorted branch TASK-C first so readiness cannot rely only on the last blocker.
	finishTask(t, c.env, "TASK-C", "DONE")
	out, err = c.run(c.repo, "task", "advance", "TASK-D")
	require.Error(t, err, out)
	assert.Contains(t, out, "TASK-B")
	assert.Contains(t, out, "review")
	assert.NotContains(t, out, "TASK-C", "ended blocker TASK-C must not be named as unfinished")

	finishTask(t, c.env, "TASK-B", "ABANDON")
	dAdvOut, err := c.run(c.repo, "task", "advance", "TASK-D")
	require.NoError(t, err, dAdvOut)
	assert.Equal(t, 4, c.ran(t))
	dStarted := decodeBlockedView(t, dAdvOut)
	require.NotNil(t, dStarted.Step)
	assert.Equal(t, "work", *dStarted.Step)
	require.Len(t, dStarted.BlockedBy, 2)
	assertBlockerEntry(t, dStarted.BlockedBy[0], "TASK-B", strPtr("abandoned"), true)
	assertBlockerEntry(t, dStarted.BlockedBy[1], "TASK-C", strPtr("done"), true)

	dShown := showBlockedView(t, c.env, "TASK-D")
	require.Len(t, dShown.BlockedBy, 2)
	assertBlockerEntry(t, dShown.BlockedBy[0], "TASK-B", strPtr("abandoned"), true)
	assertBlockerEntry(t, dShown.BlockedBy[1], "TASK-C", strPtr("done"), true)

	out, err = c.run(c.repo, "task", "advance", "TASK-E")
	require.Error(t, err, out)
	assert.Contains(t, out, "TASK-D")
	assert.Contains(t, out, "work")

	finishTask(t, c.env, "TASK-D", "DONE")
	eAdvOut, err := c.run(c.repo, "task", "advance", "TASK-E")
	require.NoError(t, err, eAdvOut)
	assert.Equal(t, 5, c.ran(t))
	eStarted := decodeBlockedView(t, eAdvOut)
	require.NotNil(t, eStarted.Step)
	assert.Equal(t, "work", *eStarted.Step)
	require.Len(t, eStarted.BlockedBy, 1)
	assertBlockerEntry(t, eStarted.BlockedBy[0], "TASK-D", strPtr("done"), true)
}

func TestTaskCreateWithAllEndedBlockersStaysBlockedAndAcceptsMoreBlockers(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "blockers", blockersWorkflow(c))
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "A1", "--workflow", "blockers", "--reason", "done blocker")
	require.NoError(t, err, out)
	finishTask(t, c.env, "A1", "DONE")

	out, err = c.run(c.repo, "task", "create", "A2", "--workflow", "blockers", "--reason", "abandoned blocker")
	require.NoError(t, err, out)
	finishTask(t, c.env, "A2", "ABANDON")

	out, err = c.run(c.repo, "task", "create", "U", "--workflow", "blockers", "--reason", "unfinished")
	require.NoError(t, err, out)
	ranBeforeE := c.ran(t)
	assert.Equal(t, 3, ranBeforeE)

	eOut, err := c.run(c.repo, "task", "create", "E", "--workflow", "blockers", "--reason", "after ended",
		"--blocked-by", "A1", "--blocked-by", "A2")
	require.NoError(t, err, eOut)
	assert.Equal(t, ranBeforeE, c.ran(t), "task created with --blocked-by must not start even when all blockers ended")
	eView := decodeBlockedView(t, eOut)
	assert.Equal(t, "blocked", eView.Kind)
	assert.Nil(t, eView.Step)
	require.Len(t, eView.BlockedBy, 2)
	assertBlockerEntry(t, eView.BlockedBy[0], "A1", strPtr("done"), true)
	assertBlockerEntry(t, eView.BlockedBy[1], "A2", strPtr("abandoned"), true)

	blockOut, err := c.run(c.repo, "task", "block", "E", "--blocked-by", "U")
	require.NoError(t, err, blockOut)
	eBlocked := decodeBlockedView(t, blockOut)
	assert.Equal(t, "blocked", eBlocked.Kind)
	require.Len(t, eBlocked.BlockedBy, 3)
	assertBlockerEntry(t, eBlocked.BlockedBy[2], "U", strPtr("work"), false)

	out, err = c.run(c.repo, "task", "advance", "E")
	require.Error(t, err, out)
	assert.Contains(t, out, "U")

	finishTask(t, c.env, "U", "DONE")
	advOut, err := c.run(c.repo, "task", "advance", "E")
	require.NoError(t, err, advOut)
	assert.Equal(t, ranBeforeE+1, c.ran(t))
	eStarted := decodeBlockedView(t, advOut)
	require.NotNil(t, eStarted.Step)
	assert.Equal(t, "work", *eStarted.Step)
	require.Len(t, eStarted.BlockedBy, 3)
	assertBlockerEntry(t, eStarted.BlockedBy[0], "A1", strPtr("done"), true)
	assertBlockerEntry(t, eStarted.BlockedBy[1], "A2", strPtr("abandoned"), true)
	assertBlockerEntry(t, eStarted.BlockedBy[2], "U", strPtr("done"), true)
}

func TestTaskBlockAddsBlockersToUnstartedTaskIdempotentlyAndEnforcesWait(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "blockers", blockersWorkflow(c))
	startRun(t, c.env)

	for _, id := range []string{"P1", "P2", "P3", "P4"} {
		out, err := c.run(c.repo, "task", "create", id, "--workflow", "blockers", "--reason", "part "+id)
		require.NoError(t, err, out)
	}
	out, err := c.run(c.repo, "task", "create", "ACC", "--workflow", "blockers", "--reason", "acceptance",
		"--blocked-by", "P1", "--blocked-by", "P2")
	require.NoError(t, err, out)

	finishTask(t, c.env, "P1", "DONE")
	finishTask(t, c.env, "P2", "DONE")

	blockOut, err := c.run(c.repo, "task", "block", "ACC", "--blocked-by", "P3", "--blocked-by", "P4")
	require.NoError(t, err, blockOut)
	accView := decodeBlockedView(t, blockOut)
	assert.Equal(t, "blocked", accView.Kind)
	require.Len(t, accView.BlockedBy, 4)
	assertBlockerEntry(t, accView.BlockedBy[0], "P1", strPtr("done"), true)
	assertBlockerEntry(t, accView.BlockedBy[1], "P2", strPtr("done"), true)
	assertBlockerEntry(t, accView.BlockedBy[2], "P3", strPtr("work"), false)
	assertBlockerEntry(t, accView.BlockedBy[3], "P4", strPtr("work"), false)

	dupOut, err := c.run(c.repo, "task", "block", "ACC", "--blocked-by", "P3")
	require.NoError(t, err, dupOut)
	dupView := decodeBlockedView(t, dupOut)
	require.Len(t, dupView.BlockedBy, 4)

	out, err = c.run(c.repo, "task", "advance", "ACC")
	require.Error(t, err, out)
	assert.Contains(t, out, "P3")
	assert.Contains(t, out, "P4")

	finishTask(t, c.env, "P3", "DONE")
	out, err = c.run(c.repo, "task", "advance", "ACC")
	require.Error(t, err, out)
	assert.Contains(t, out, "P4")
	assert.NotContains(t, out, "P3")

	finishTask(t, c.env, "P4", "DONE")
	advOut, err := c.run(c.repo, "task", "advance", "ACC")
	require.NoError(t, err, advOut)
	advView := decodeBlockedView(t, advOut)
	require.NotNil(t, advView.Step)
	assert.Equal(t, "work", *advView.Step)
}

func TestTaskBlockersRefusalsCreateBlockAdvanceAndStartCommandFailure(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "blockers", blockersWorkflow(c))
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "ROOT", "--workflow", "blockers", "--reason", "root")
	require.NoError(t, err, out)
	out, err = c.run(c.repo, "task", "create", "ENDED", "--workflow", "blockers", "--reason", "ended")
	require.NoError(t, err, out)
	finishTask(t, c.env, "ENDED", "DONE")

	out, err = c.run(c.repo, "task", "create", "A", "--workflow", "blockers", "--reason", "A", "--blocked-by", "ROOT")
	require.NoError(t, err, out)
	out, err = c.run(c.repo, "task", "create", "B", "--workflow", "blockers", "--reason", "B", "--blocked-by", "A")
	require.NoError(t, err, out)
	out, err = c.run(c.repo, "task", "create", "C", "--workflow", "blockers", "--reason", "C", "--blocked-by", "B")
	require.NoError(t, err, out)

	t.Run("task create refuses unknown blocker and self-block without creating task", func(t *testing.T) {
		out, err := c.run(c.repo, "task", "create", "BAD-UNK", "--workflow", "blockers", "--reason", "r", "--blocked-by", "NOPE")
		require.Error(t, err, out)
		assert.Contains(t, out, "NOPE")
		_, err = c.run(c.repo, "task", "show", "BAD-UNK")
		require.Error(t, err)

		out, err = c.run(c.repo, "task", "create", "BAD-SELF", "--workflow", "blockers", "--reason", "r", "--blocked-by", "BAD-SELF")
		require.Error(t, err, out)
		assert.Contains(t, strings.ToLower(out), "cycle")
		assert.NotContains(t, out, "does not exist")
		_, err = c.run(c.repo, "task", "show", "BAD-SELF")
		require.Error(t, err)
	})

	t.Run("task block refuses missing flag, unknown blocker, self-block, cycles, and mixed invalid batches atomically", func(t *testing.T) {
		out, err := c.run(c.repo, "task", "block", "A")
		require.Error(t, err, out)

		out, err = c.run(c.repo, "task", "block", "A", "--blocked-by", "NOPE")
		require.Error(t, err, out)
		assert.Contains(t, out, "NOPE")

		out, err = c.run(c.repo, "task", "block", "A", "--blocked-by", "A")
		require.Error(t, err, out)
		assert.Contains(t, strings.ToLower(out), "cycle")

		out, err = c.run(c.repo, "task", "block", "A", "--blocked-by", "B")
		require.Error(t, err, out)
		assert.Contains(t, strings.ToLower(out), "cycle")

		out, err = c.run(c.repo, "task", "block", "A", "--blocked-by", "C")
		require.Error(t, err, out)
		assert.Contains(t, strings.ToLower(out), "cycle")

		out, err = c.run(c.repo, "task", "block", "A", "--blocked-by", "ENDED", "--blocked-by", "NOPE")
		require.Error(t, err, out)
		assert.Contains(t, out, "NOPE")
		assert.Equal(t, []string{"ROOT"}, listTaskRows(t, c.env)["A"].BlockedBy, "mixed batch with unknown blocker must not persist valid blockers")

		out, err = c.run(c.repo, "task", "block", "A", "--blocked-by", "ENDED", "--blocked-by", "C")
		require.Error(t, err, out)
		assert.Contains(t, strings.ToLower(out), "cycle")
		assert.Equal(t, []string{"ROOT"}, listTaskRows(t, c.env)["A"].BlockedBy, "mixed batch with cycle must not persist valid blockers")
	})

	t.Run("task block refuses started and ended tasks naming their current step", func(t *testing.T) {
		out, err := c.run(c.repo, "task", "block", "ROOT", "--blocked-by", "ENDED")
		require.Error(t, err, out)
		assert.Contains(t, out, "work")
		assert.Empty(t, listTaskRows(t, c.env)["ROOT"].BlockedBy)

		out, err = c.run(c.repo, "task", "block", "ENDED", "--blocked-by", "ROOT")
		require.Error(t, err, out)
		assert.Contains(t, out, "done")
		assert.Empty(t, listTaskRows(t, c.env)["ENDED"].BlockedBy)
	})

	t.Run("task advance on blocked task refuses event and --workflow flag", func(t *testing.T) {
		out, err := c.run(c.repo, "task", "create", "READY", "--workflow", "blockers", "--reason", "ready", "--blocked-by", "ENDED")
		require.NoError(t, err, out)

		out, err = c.run(c.repo, "task", "advance", "READY", "DONE")
		require.Error(t, err, out)
		assert.Equal(t, "blocked", showBlockedView(t, c.env, "READY").Kind)

		out, err = c.run(c.repo, "task", "advance", "READY", "--workflow", "blockers")
		require.Error(t, err, out)
		assert.Equal(t, "blocked", showBlockedView(t, c.env, "READY").Kind)
	})

	t.Run("refused start-step command leaves blocked task unstarted until allowed", func(t *testing.T) {
		writeWorkflow(t, c.repo, "disallowed", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand("git", ["--version"]));
exports.description = "Start step needs git";
exports.workflow = () => {
  const wf = new Workflow("disallowed");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
		// The command allowlist is checked when task advance attempts to start the task.
		out, err := c.run(c.repo, "task", "create", "CMD-WAIT", "--workflow", "disallowed", "--reason", "needs git", "--blocked-by", "ENDED")
		require.NoError(t, err, out)
		assert.Equal(t, "blocked", decodeBlockedView(t, out).Kind)

		out, err = c.run(c.repo, "task", "advance", "CMD-WAIT")
		require.Error(t, err, out)
		assert.Contains(t, out, "git")
		assert.Equal(t, "blocked", showBlockedView(t, c.env, "CMD-WAIT").Kind)

		require.NoError(t, os.WriteFile(filepath.Join(c.repo, "lgtm.local.yaml"), []byte(
			"allowed-programs: ["+strconv.Quote(c.helper)+", git]\n",
		), 0o644))
		out, err = c.run(c.repo, "task", "advance", "CMD-WAIT")
		require.NoError(t, err, out)
		started := decodeBlockedView(t, out)
		require.NotNil(t, started.Step)
		assert.Equal(t, "work", *started.Step)
	})
}

type gateSlot struct {
	entered string
	release string
}

type stepGates struct {
	slots []gateSlot
}

func newStepGates(t *testing.T, n int) *stepGates {
	t.Helper()
	dir := t.TempDir()
	slots := make([]gateSlot, n)
	for i := range n {
		slots[i] = gateSlot{
			entered: filepath.Join(dir, fmt.Sprintf("entered-%d", i)),
			release: filepath.Join(dir, fmt.Sprintf("release-%d", i)),
		}
	}
	g := &stepGates{slots: slots}
	t.Cleanup(g.releaseAll)
	return g
}

func (g *stepGates) release(slot int) {
	_ = os.WriteFile(g.slots[slot].release, []byte("go\n"), 0o644)
}

func (g *stepGates) releaseAll() {
	for i := range g.slots {
		g.release(i)
	}
}

func (g *stepGates) args() []string {
	out := make([]string, 0, len(g.slots)*2)
	for _, s := range g.slots {
		out = append(out, s.entered, s.release)
	}
	return out
}

func (g *stepGates) waitEntered(t *testing.T, slot int, ch <-chan cliResult) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(g.slots[slot].entered); err == nil {
			return
		}
		select {
		case res := <-ch:
			require.Failf(t, "CLI command exited before claiming start-step gate", "slot=%d err=%v out=%s", slot, res.err, res.out)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.Failf(t, "timed out waiting for start-step gate claim", "slot=%d", slot)
}

func waitForCLI(t *testing.T, ch <-chan cliResult, label string) cliResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(10 * time.Second):
		require.Failf(t, "timed out waiting for CLI command", "%s", label)
		return cliResult{}
	}
}

func gatedStartWorkflow(t *testing.T, c commandSpace, name string, gates *stepGates) string {
	t.Helper()
	gateArgs, err := json.Marshal(gates.args())
	require.NoError(t, err)
	return c.js() + "const GATE_ARGS = " + string(gateArgs) + ";\n" + `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-out", "started", "-append", MARKER].concat(GATE_ARGS)));
const rev = new Role("dev");
exports.description = "Workflow whose start step pauses on gate files";
exports.workflow = () => {
  const wf = new Workflow(` + strconv.Quote(name) + `);
  wf.addStep("work", new Step(
    dev.slot("do work")
      .addOutcome("NEXT", "to review")
      .addOutcome("DONE", "finished")
  ));
  wf.addStep("review", new Step(
    rev.slot("review work")
      .addOutcome("DONE", "finished")
  ));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "review", "NEXT");
  wf.addTransition("work", "done", "DONE");
  wf.addTransition("review", "done", "DONE");
  return wf;
};
`
}

func TestTaskAdvanceRefusesNewBlockerAddedDuringStartStepProgram(t *testing.T) {
	c := newCommandSpace(t)
	gates := newStepGates(t, 1)

	writeWorkflow(t, c.repo, "blockers", blockersWorkflow(c))
	writeWorkflow(t, c.repo, "slow", gatedStartWorkflow(t, c, "slow", gates))
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "TASK-A", "--workflow", "blockers", "--reason", "done root")
	require.NoError(t, err, out)
	finishTask(t, c.env, "TASK-A", "DONE")

	out, err = c.run(c.repo, "task", "create", "TASK-C", "--workflow", "blockers", "--reason", "active blocker")
	require.NoError(t, err, out)

	createCh := startCLI(t, c.env, gates.releaseAll, "task", "create", "TASK-B", "--workflow", "slow", "--reason", "slow start", "--blocked-by", "TASK-A")
	createRes := waitForCLI(t, createCh, "task create TASK-B")
	require.NoError(t, createRes.err, createRes.out)
	createView := decodeBlockedView(t, createRes.out)
	assert.Equal(t, "blocked", createView.Kind)
	assert.Nil(t, createView.Step)

	ranBefore := c.ran(t)
	advCh := startCLI(t, c.env, gates.releaseAll, "task", "advance", "TASK-B")
	gates.waitEntered(t, 0, advCh)
	assert.Equal(t, ranBefore+1, c.ran(t), "start-step program must have started before waiting on gate")

	blockCh := startCLI(t, c.env, gates.releaseAll, "task", "block", "TASK-B", "--blocked-by", "TASK-C")
	blockRes := waitForCLI(t, blockCh, "task block TASK-B")
	require.NoError(t, blockRes.err, blockRes.out)
	blockView := decodeBlockedView(t, blockRes.out)
	assert.Equal(t, "blocked", blockView.Kind)
	require.Len(t, blockView.BlockedBy, 2)
	assertBlockerEntry(t, blockView.BlockedBy[0], "TASK-A", strPtr("done"), true)
	assertBlockerEntry(t, blockView.BlockedBy[1], "TASK-C", strPtr("work"), false)

	gates.release(0)

	advRes := waitForCLI(t, advCh, "task advance TASK-B")
	require.Error(t, advRes.err, advRes.out)
	assert.Contains(t, advRes.out, "TASK-C")
	assert.Greater(t, c.ran(t), ranBefore, "start-step program having run before write-transaction refusal is accepted")

	bView := showBlockedView(t, c.env, "TASK-B")
	assert.Equal(t, "blocked", bView.Kind)
	assert.Nil(t, bView.Step)
	require.Len(t, bView.BlockedBy, 2)
	assertBlockerEntry(t, bView.BlockedBy[0], "TASK-A", strPtr("done"), true)
	assertBlockerEntry(t, bView.BlockedBy[1], "TASK-C", strPtr("work"), false)
}

func TestTaskAdvanceRefusesOverlappingStart(t *testing.T) {
	cases := []struct {
		name          string
		outcome       string
		advanceBefore bool
		wantKind      string
		wantStep      string
		wantAfterKind string
		wantAfterStep string
	}{
		{
			name:          "while task remains on start step",
			outcome:       "NEXT",
			advanceBefore: false,
			wantKind:      "agent",
			wantStep:      "work",
			wantAfterKind: "agent",
			wantAfterStep: "review",
		},
		{
			name:          "after task advances to later active step",
			outcome:       "NEXT",
			advanceBefore: true,
			wantKind:      "agent",
			wantStep:      "review",
		},
		{
			name:          "after task reaches exit",
			outcome:       "DONE",
			advanceBefore: true,
			wantKind:      "exit",
			wantStep:      "done",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newCommandSpace(t)
			gates := newStepGates(t, 2)

			writeWorkflow(t, c.repo, "blockers", blockersWorkflow(c))
			writeWorkflow(t, c.repo, "gated", gatedStartWorkflow(t, c, "gated", gates))
			startRun(t, c.env)

			out, err := c.run(c.repo, "task", "create", "TASK-A", "--workflow", "blockers", "--reason", "done root")
			require.NoError(t, err, out)
			finishTask(t, c.env, "TASK-A", "DONE")

			createCh := startCLI(t, c.env, gates.releaseAll, "task", "create", "TASK-B", "--workflow", "gated", "--reason", "concurrent start", "--blocked-by", "TASK-A")
			createRes := waitForCLI(t, createCh, "task create TASK-B")
			require.NoError(t, createRes.err, createRes.out)
			createView := decodeBlockedView(t, createRes.out)
			assert.Equal(t, "blocked", createView.Kind)
			assert.Nil(t, createView.Step)

			ranBefore := c.ran(t)
			adv1Ch := startCLI(t, c.env, gates.releaseAll, "task", "advance", "TASK-B")
			gates.waitEntered(t, 0, adv1Ch)

			adv2Ch := startCLI(t, c.env, gates.releaseAll, "task", "advance", "TASK-B")
			gates.waitEntered(t, 1, adv2Ch)
			assert.Equal(t, ranBefore+2, c.ran(t), "both overlapping task advance calls ran the start-step program")

			gates.release(0)
			adv1Res := waitForCLI(t, adv1Ch, "first task advance")
			require.NoError(t, adv1Res.err, adv1Res.out)
			adv1View := decodeBlockedView(t, adv1Res.out)
			require.NotNil(t, adv1View.Step)
			assert.Equal(t, "work", *adv1View.Step)

			if tc.advanceBefore {
				finishTask(t, c.env, "TASK-B", tc.outcome)
			} else {
				out, err = c.run(c.repo, "task", "report", "TASK-B", "dev", tc.outcome, "--file", writeAnswerFile(t, tc.outcome+"\n"))
				require.NoError(t, err, out)
			}
			beforeSecondView := showBlockedView(t, c.env, "TASK-B")
			assert.Equal(t, tc.wantKind, beforeSecondView.Kind)
			require.NotNil(t, beforeSecondView.Step)
			assert.Equal(t, tc.wantStep, *beforeSecondView.Step)

			gates.release(1)
			adv2Res := waitForCLI(t, adv2Ch, "second task advance")
			var exitErr *exec.ExitError
			require.ErrorAs(t, adv2Res.err, &exitErr, adv2Res.out)
			assert.Equal(t, 1, exitErr.ExitCode(), adv2Res.out)

			afterView := showBlockedView(t, c.env, "TASK-B")
			assert.Equal(t, tc.wantKind, afterView.Kind)
			require.NotNil(t, afterView.Step)
			assert.Equal(t, tc.wantStep, *afterView.Step)
			require.Len(t, afterView.BlockedBy, 1)
			assertBlockerEntry(t, afterView.BlockedBy[0], "TASK-A", strPtr("done"), true)

			if tc.wantAfterStep != "" {
				out, err = c.run(c.repo, "task", "advance", "TASK-B")
				require.NoError(t, err, out)
				nextView := decodeBlockedView(t, out)
				assert.Equal(t, tc.wantAfterKind, nextView.Kind)
				require.NotNil(t, nextView.Step)
				assert.Equal(t, tc.wantAfterStep, *nextView.Step)
			}
		})
	}
}

func TestTaskDeleteWithBlockers(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "two", `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Two-step workflow";
exports.workflow = () => {
  const wf = new Workflow("two");
  wf.addStep("first", new Step(dev.slot("one").addOutcome("NEXT", "next")));
  wf.addStep("second", new Step(dev.slot("two").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("first");
  wf.addTransition("first", "second", "NEXT");
  wf.addTransition("second", "done", "DONE");
  return wf;
};
`)
	startRun(t, w)

	out, err := w.run(w.repo, "task", "create", "A", "--workflow", "two", "--reason", "first")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "B", "--workflow", "two", "--reason", "blocked by A", "--blocked-by", "A")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "C", "--workflow", "two", "--reason", "blocked by B", "--blocked-by", "B")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "delete", "C")
	require.NoError(t, err, out)
	assert.NotContains(t, listTaskRows(t, w), "C")
	_, err = w.run(w.repo, "task", "show", "C")
	require.Error(t, err)

	out, err = w.run(w.repo, "task", "delete", "A")
	require.Error(t, err, out)
	assert.Contains(t, out, "B")
	assert.Contains(t, listTaskRows(t, w), "A")

	out, err = w.run(w.repo, "task", "report", "A", "dev", "NEXT", "--file", writeAnswerFile(t, "next\n"))
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "advance", "A")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "delete", "A")
	require.Error(t, err, out)
	assert.Contains(t, out, "B", "dependent refusal must take precedence over untouched check")

	out, err = w.run(w.repo, "task", "create", "X", "--workflow", "two", "--reason", "untouched")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "Y", "--workflow", "two", "--reason", "depends on X", "--blocked-by", "X")
	require.NoError(t, err, out)
	// Invalid local settings verify that task delete can run without loading them.
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("harnesses:\n  dev: no-such-harness\n"), 0o644))

	out, err = w.run(w.repo, "task", "delete", "X")
	require.Error(t, err, out)
	assert.Contains(t, out, "Y")

	out, err = w.run(w.repo, "task", "delete", "Y")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "delete", "X")
	require.NoError(t, err, out)
	rows := listTaskRows(t, w)
	assert.NotContains(t, rows, "X")
	assert.NotContains(t, rows, "Y")
}

func TestBlockedTaskValuesReadCommandsAndMigration8Compatibility(t *testing.T) {
	t.Run("task create --blocked-by validates values, snapshots workflow, and read commands handle blocked tasks", func(t *testing.T) {
		c := newCommandSpace(t)
		require.NoError(t, os.WriteFile(filepath.Join(c.repo, "lgtm.local.yaml"), []byte(
			"allowed-programs: ["+strconv.Quote(c.helper)+"]\nmodels:\n  dev: [m1]\n",
		), 0o644))
		writeWorkflow(t, c.repo, "simple", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-out", "from-snapshot", "-append", MARKER]));
exports.description = "snapshot workflow";
exports.workflow = () => {
  const wf = new Workflow("simple");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
		startRun(t, c.env)

		out, err := c.run(c.repo, "task", "create", "A", "--workflow", "simple", "--reason", "blocker")
		require.NoError(t, err, out)
		finishTask(t, c.env, "A", "DONE")

		out, err = c.run(c.repo, "task", "create", "BAD-SET", "--workflow", "simple", "--reason", "bad",
			"--blocked-by", "A", "--set", "harnesses.dev=no-such-harness")
		require.Error(t, err, out)

		out, err = c.run(c.repo, "task", "create", "B", "--workflow", "simple", "--reason", "with value",
			"--blocked-by", "A", "--set", "models.dev=[m2]")
		require.NoError(t, err, out)

		for _, args := range [][]string{
			{"workflow", "show", "--task", "B"},
			{"workflow", "draw", "--task", "B"},
			{"config", "--task", "B"},
			{"limits", "--task", "B"},
		} {
			out, err = c.run(c.repo, args...)
			require.NoError(t, err, strings.Join(args, " ")+":\n"+out)
		}

		// fetchReport reads /api/report from a temporary lgtm report process.
		rep := fetchReport(t, c.env)
		var foundB *report.Task
		for i := range rep.Tasks {
			if rep.Tasks[i].ID == "B" {
				foundB = &rep.Tasks[i]
				break
			}
		}
		require.NotNil(t, foundB, "report must include blocked task B")
		assert.Empty(t, foundB.Step)
		assert.Zero(t, foundB.Round)
		assert.Empty(t, foundB.Visits)

		editedMarker := filepath.Join(t.TempDir(), "edited-marker")
		writeWorkflow(t, c.repo, "simple", c.js()+"const EDITED_MARKER = "+strconv.Quote(editedMarker)+";\n"+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-out", "from-disk-edit", "-append", EDITED_MARKER]));
exports.description = "edited workflow";
exports.workflow = () => {
  const wf = new Workflow("simple");
  wf.addStep("edited-start", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("edited-start");
  wf.addTransition("edited-start", "done", "DONE");
  return wf;
};
`)

		advOut, err := c.run(c.repo, "task", "advance", "B")
		require.NoError(t, err, advOut)
		advView := decodeBlockedView(t, advOut)
		require.NotNil(t, advView.Step)
		assert.Equal(t, "work", *advView.Step, "task advance must enter the snapshotted start step, not the edited workflow on disk")
		require.Len(t, advView.Launches, 1)
		assert.Equal(t, "m2", advView.Launches[0].Model)
		assert.Equal(t, 2, c.ran(t), "task advance must run the snapshotted start-step command")
		assert.NoFileExists(t, editedMarker, "task advance must not run the edited workflow command from disk")
	})

	t.Run("migration 8 database opens cleanly in CLI and allows new blocked tasks depending on existing ones", func(t *testing.T) {
		w := workspace(t, "", "")
		writeWorkflow(t, w.repo, "simple", minimal("simple", "simple workflow"))

		migSrc, err := filepath.Abs(filepath.Join("..", "..", "internal", "store", "migrations"))
		require.NoError(t, err)
		known := t.TempDir()
		files, err := filepath.Glob(filepath.Join(migSrc, "0000[1-8]_*.sql"))
		require.NoError(t, err)
		require.Len(t, files, 8)
		for _, f := range files {
			body, err := os.ReadFile(f)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(known, filepath.Base(f)), body, 0o644))
		}

		dbPath := filepath.Join(w.data, "lgtm", "lgtm.db")
		require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
		conn, err := sql.Open("sqlite", dbPath)
		require.NoError(t, err)
		p, err := goose.NewProvider(goose.DialectSQLite3, conn, os.DirFS(known))
		require.NoError(t, err)
		_, err = p.Up(context.Background())
		require.NoError(t, err)

		wfSrc := minimal("simple", "simple workflow")
		_, err = conn.Exec(`
INSERT INTO runs (id, repo, started) VALUES (1, ?, '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round, workflow, workflow_file, workflow_digest, start_state, reason, sdk_version, has_worktree, entry_key)
  VALUES (1, 'OLD-1', 'work', 1, 'simple', '.lgtm/workflows/simple.js', 'deadbeef', 'work', 'before migration 9', 2, 0, '');
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha, worktree)
  VALUES (1, 'OLD-1', 0, 'work', 1, '2026-12-01T00:01:00.000Z', '', '', '', '');
INSERT INTO visit_briefs (run, task, visit_seq, seq, kind, slot, role)
  VALUES (1, 'OLD-1', 0, 0, 'slot', 'dev', 'dev');
INSERT INTO task_workflow_modules (run, task, path, content)
  VALUES (1, 'OLD-1', 'simple.js', ?);
INSERT INTO task_states (run, task, name, parent, kind, initial_state, seq) VALUES
  (1, 'OLD-1', 'work', '', 'agent', '', 0),
  (1, 'OLD-1', 'done', '', 'exit', '', 1);
INSERT INTO task_assignments (run, task, state, seq, slot, role)
  VALUES (1, 'OLD-1', 'work', 0, 'dev', 'dev');
INSERT INTO task_outcomes (run, task, state, seq, assignment_seq, name, meaning)
  VALUES (1, 'OLD-1', 'work', 0, 0, 'DONE', 'done');
INSERT INTO task_transitions (run, task, from_state, idx, to_state, outcome)
  VALUES (1, 'OLD-1', 'work', 0, 'done', 'DONE');`, w.repo, wfSrc)
		require.NoError(t, err)
		require.NoError(t, conn.Close())

		rows := listTaskRows(t, w)
		require.Contains(t, rows, "OLD-1")
		require.NotNil(t, rows["OLD-1"].Step)
		assert.Equal(t, "work", *rows["OLD-1"].Step)

		oldView := showBlockedView(t, w, "OLD-1")
		require.NotNil(t, oldView.Step)
		assert.Equal(t, "work", *oldView.Step)

		out, err := w.run(w.repo, "task", "create", "NEW-1", "--workflow", "simple", "--reason", "depends on migrated", "--blocked-by", "OLD-1")
		require.NoError(t, err, out)
		newView := decodeBlockedView(t, out)
		assert.Equal(t, "blocked", newView.Kind)
		require.Len(t, newView.BlockedBy, 1)
		assertBlockerEntry(t, newView.BlockedBy[0], "OLD-1", strPtr("work"), false)
	})
}
