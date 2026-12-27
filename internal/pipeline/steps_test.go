package pipeline_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

func atReview(t *testing.T, e pipeline.Env) (*pipeline.Task, pipeline.StepCommands) {
	t.Helper()
	task := start(t, e)
	report(t, e, task, "dev", "", "DONE")
	return task, advance(t, e, task, "")
}

func run(t *testing.T, cmds pipeline.StepCommands) {
	t.Helper()
	require.NoError(t, cmds.Prepare())
	require.NoError(t, cmds.Run(context.Background()))
}

func commandFiles(t *testing.T, e pipeline.Env, b pipeline.VisitBrief) []string {
	t.Helper()
	var out []string
	for _, it := range b.Items {
		if it.Kind == "command" {
			out = append(out, underTasks(t, e, it.Value))
		}
	}
	return out
}

func TestATaskGoesFromStepToStepAndRecordsItsVisits(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)
	report(t, e, task, "dev", "", "DONE")
	advance(t, e, task, "")
	report(t, e, task, "reviewer", "", "FOUND")
	advance(t, e, task, "")

	assert.Equal(t, "build", task.Step)
	assert.Equal(t, 2, task.Round)
	require.Len(t, task.Visits, 3)
	assert.Equal(t, "round 1 of T: a reason, 0 answers, after nothing", task.Visits[0].Briefs[0].Items[0].Value)
	assert.Equal(t, "round 2 of T: a reason, 1 answers, after FOUND", task.Visits[2].Briefs[0].Items[0].Value)
	assert.Equal(t, "DONE", task.Visits[0].Outcome)
	assert.False(t, task.Visits[0].Left.IsZero())
	assert.Equal(t, []workflow.Edge{{From: "build", TransitionIdx: 0, To: "work/built"}, {From: "work", TransitionIdx: 0, To: "review"}}, task.Visits[0].Edges)

	report(t, e, task, "dev", "", "DONE")
	advance(t, e, task, "")
	report(t, e, task, "reviewer", "", "FOUND")
	advance(t, e, task, "")
	assert.Equal(t, "approve", task.Step, "the limit of the loop is used up")
	advance(t, e, task, "PASS")
	assert.Equal(t, "done", task.Step)
	assert.Zero(t, task.Round)
	assert.Nil(t, task.CurrentVisit())
}

func TestABlockedTaskStartsOnceItsBlockersHaveEnded(t *testing.T) {
	e := featureEnv(t)
	blockers := func(first *pipeline.Task) *pipeline.BlockerGraph {
		return pipeline.NewState(map[string]*pipeline.Task{"FIRST": first, "T": waiting("FIRST")}).BlockerGraph()
	}

	_, err := e.Advance(context.Background(), waiting("FIRST"), pipeline.Decision{}, blockers(at("gate")), time.Now())
	assert.ErrorContains(t, err, "blocked by FIRST")

	task := waiting("FIRST")
	_, err = e.Advance(context.Background(), task, pipeline.Decision{}, blockers(ended("done")), time.Now())
	require.NoError(t, err)
	assert.Equal(t, "build", task.Step)
	assert.Equal(t, 1, task.Round)
}

func TestARerouteEndsTheTaskOnlyWhenItsTargetCanRun(t *testing.T) {
	e := featureEnv(t)
	dir := filepath.Join(e.Repo, ".lgtm", "workflows")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	target := filepath.Join(dir, "hotfix.js")
	source, err := os.ReadFile(filepath.Join("testdata", "feature.js"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(target, source, 0o644))
	rerouted := func() *pipeline.Task {
		task := start(t, e)
		_, err := e.Report(context.Background(), task, pipeline.Report{Slot: "dev", Outcome: workflow.ReroutedOutcome, Reroute: "hotfix"}, time.Now())
		require.NoError(t, err)
		return task
	}
	task, late := rerouted(), rerouted()

	advance(t, e, task, "")
	assert.Equal(t, workflow.ReroutedOutcome, task.Step)
	assert.Equal(t, "hotfix", task.RerouteWorkflow)

	require.NoError(t, os.WriteFile(target, bytes.Replace(source, []byte(`wf.addExit("done");`), []byte(`wf.addExit("done"); wf.addStep("orphan", new Gate("?").addOutcome("PASS", "ok")); wf.addTransition("orphan", "done", "PASS");`), 1), 0o644))
	_, err = e.Advance(context.Background(), late, pipeline.Decision{}, nil, time.Now())
	assert.ErrorContains(t, err, `reroute target "hotfix"`)
}

func TestAStepThatCannotWorkIsNotEntered(t *testing.T) {
	for name, tc := range map[string]struct {
		settings settings.Settings
		want     string
	}{
		"no model for a role of the next step": {
			settings.Settings{Models: models("dev: opus; writer: opus"), AllowedPrograms: []string{"git"}},
			`no models configured for role "reviewer"`,
		},
		"names of launch files that collide": {
			settings.Settings{Models: models("dev: opus; writer: opus; reviewer: x, x.md"), AllowedPrograms: []string{"git"}},
			"must not end in .md",
		},
		"a program that is not allowed": {settings.Settings{Models: models("default: opus")}, "allowed-programs"},
	} {
		t.Run(name, func(t *testing.T) {
			e := featureEnv(t)
			task := start(t, e)
			report(t, e, task, "dev", "", "DONE")
			e.Settings = &tc.settings

			_, err := e.Advance(context.Background(), task, pipeline.Decision{}, nil, time.Now())

			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestEveryCommandOfAStepRunsOnceAndItsFileGoesToThoseWhoAskedForIt(t *testing.T) {
	e := featureEnv(t)
	task, cmds := atReview(t, e)

	briefs := task.CurrentVisit().Briefs
	assert.Equal(t, []string{"commands/review/1-1.yaml", "commands/review/1-2.yaml"}, commandFiles(t, e, briefs[0]))
	assert.Equal(t, []string{"commands/review/1-1.yaml", "commands/review/1-3.yaml"}, commandFiles(t, e, briefs[1]))
	require.NoError(t, cmds.Prepare())
	assert.Len(t, task.UnfinishedCommands(), 3)
	assert.Equal(t, []string{"--exec-path"}, task.UnfinishedCommands()[2].Args)

	require.NoError(t, cmds.Run(context.Background()))

	assert.Empty(t, task.UnfinishedCommands(), "a non-zero exit code is a result")
	files, err := filepath.Glob(filepath.Join(e.Repo, ".lgtm", "tasks", "T", "commands", "review", "*"))
	require.NoError(t, err)
	assert.Len(t, files, 3)
}

func TestACommandThatCouldNotRunIsNamedAndTheNextOnesRun(t *testing.T) {
	e := featureEnv(t)
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte("not a program"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git.exe"), []byte("not a program"), 0o755))
	t.Setenv("PATH", bin)
	task, cmds := atReview(t, e)

	run(t, cmds)

	unfinished := task.UnfinishedCommands()
	require.Len(t, unfinished, 3)
	assert.Equal(t, "git", unfinished[2].Program)
	assert.Equal(t, []string{"--exec-path"}, unfinished[2].Args)
	assert.Equal(t, e.Repo, unfinished[2].Cwd)
	assert.NotEmpty(t, unfinished[2].Error)

	require.NoError(t, os.WriteFile(unfinished[0].File, []byte("error: pathspec did not match\n"), 0o644))
	assert.Len(t, task.UnfinishedCommands(), 2, "an output written by hand is a result")
}

func TestStepCommandsRunInTheWorktreeWhenItExists(t *testing.T) {
	e := featureEnv(t)
	e.Snap = workflowOf(t, "worktree.js")
	e.Settings.AllowedPrograms = []string{"git", "./check"}
	begin := func() (*pipeline.Task, pipeline.StepCommands, error) {
		task := &pipeline.Task{Workflow: "worktree"}
		cmds, err := e.Start(context.Background(), task, time.Now())
		return task, cmds, err
	}
	runs := func(where string) {
		t.Helper()
		task, cmds, err := begin()
		require.NoError(t, err)
		run(t, cmds)
		data, err := os.ReadFile(filepath.Join(e.Repo, ".lgtm", "tasks", "T", commandFiles(t, e, task.Visits[0].Briefs[0])[1]))
		require.NoError(t, err)
		var log workflow.CommandLog
		require.NoError(t, yaml.Unmarshal(data, &log))
		assert.Equal(t, where, log.Cwd)
		assert.Equal(t, "checked", log.Stdout)
	}
	_, _, err := begin()
	assert.ErrorContains(t, err, "./check")

	writeCheckScript(t, e.Repo)
	runs(e.Repo)
	writeCheckScript(t, filepath.Join(e.Repo, "tree"))
	runs(filepath.Join(e.Repo, "tree"))
}

func confirmed(t *testing.T, e pipeline.Env, task *pipeline.Task, to string) string {
	t.Helper()
	visits := len(task.Visits)
	_, err := e.Move(context.Background(), task, pipeline.Move{To: to, Reason: "by hand"}, time.Now())
	require.ErrorContains(t, err, "nothing has changed yet")
	require.ErrorContains(t, err, "lgtm task advance T")
	require.Len(t, task.Visits, visits)
	return regexp.MustCompile(`--confirm (\w+)`).FindStringSubmatch(err.Error())[1]
}

func move(t *testing.T, e pipeline.Env, task *pipeline.Task, to string) {
	t.Helper()
	_, err := e.Move(context.Background(), task, pipeline.Move{To: to, Reason: "by hand", Confirm: confirmed(t, e, task, to)}, time.Now())
	require.NoError(t, err)
}

func TestAConfirmedMovePutsTheTaskOnAnyStepAndKeepsTheReason(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)

	move(t, e, task, "review")
	assert.Equal(t, "review", task.Step)
	assert.Equal(t, 1, task.Round)
	assert.Equal(t, "moved", task.Visits[0].Outcome)
	assert.Equal(t, "by hand", task.Visits[0].MoveReason)
	assert.False(t, task.Visits[0].Left.IsZero())
	assert.Empty(t, task.Visits[0].Edges, "no transition was taken")

	move(t, e, task, "build")
	assert.Equal(t, 2, task.Round)
	report(t, e, task, "dev", "", "DONE")
	advance(t, e, task, "")
	assert.Equal(t, "review", task.Step, "a moved task goes on by its workflow")

	move(t, e, task, "done")
	assert.Equal(t, "done", task.Step)
	assert.Nil(t, task.CurrentVisit())
}

func TestTheCodeOfAMoveHoldsForThatMoveOnly(t *testing.T) {
	e := featureEnv(t)
	task := start(t, e)
	code := confirmed(t, e, task, "review")
	attempt := func(to string) error {
		_, err := e.Move(context.Background(), task, pipeline.Move{To: to, Reason: "by hand", Confirm: code}, time.Now())
		return err
	}

	assert.ErrorContains(t, attempt("approve"), "nothing has changed yet")
	require.NoError(t, attempt("review"))
	assert.ErrorContains(t, attempt("review"), "nothing has changed yet")
}

func TestAMoveKeepsLoopCountsThatOnlyTheOwnerResets(t *testing.T) {
	e := featureEnv(t)
	task, _ := atReview(t, e)
	report(t, e, task, "reviewer", "", "FOUND")
	advance(t, e, task, "")

	move(t, e, task, "approve")
	move(t, e, task, "review")

	assert.Equal(t, []string{"review --FOUND--> work: 1 of 1"}, task.Loops(&e.Snap.Graph))
}

func TestAMoveIsRefusedWithTheWayOut(t *testing.T) {
	e := featureEnv(t)
	for name, tc := range map[string]struct {
		task       *pipeline.Task
		to, reason string
		want       string
	}{
		"no reason":              {at("build"), "review", " ", "needs a reason"},
		"a step that is unknown": {at("build"), "nowhere", "by hand", "steps: build, review, approve, done"},
		"a nested workflow":      {at("build"), "work", "by hand", `no step "work" to stand at`},
		"the rerouted exit":      {at("build"), workflow.ReroutedOutcome, "by hand", `no step "rerouted" to stand at`},
		"a blocked task":         {waiting("FIRST"), "review", "by hand", "lgtm task advance T"},
		"a task that has ended":  {ended("done"), "review", "by hand", "lgtm task create"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.Move(context.Background(), tc.task, pipeline.Move{To: tc.to, Reason: tc.reason}, time.Now())
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
