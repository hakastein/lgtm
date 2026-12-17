package pipeline_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
)

func builtin(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte("models: [m]\n"), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

func begin(t *testing.T) (*pipeline.State, *machine.Machine) {
	t.Helper()
	st, m := pipeline.NewState(nil), builtin(t)
	st.Tasks["T-1"] = pipeline.Start(m, st.Now())
	return st, m
}

func walk(t *testing.T, st *pipeline.State, m *machine.Machine, events ...string) *pipeline.Task {
	t.Helper()
	task := st.Tasks["T-1"]
	for _, event := range events {
		var err error
		task, err = st.Advance("T-1", event, m, nil)
		require.NoError(t, err, event)
	}
	return task
}

var toReview = []string{"DONE", "DONE", "APPROVED", "DONE", "DONE", "DONE"}

var (
	fix      = machine.Edge{From: "review-triage", Event: "FIX", To: "development"}
	fixTests = machine.Edge{From: "review-triage", Event: "FIX_TESTS", To: "tests"}
	qaFail   = machine.Edge{From: "qa", Event: "FAIL", To: "failed"}
	ciFail   = machine.Edge{From: "ci", Event: "FAIL", To: "failed"}
)

func limit(t *testing.T, m *machine.Machine, e machine.Edge) int {
	t.Helper()
	n := m.Limit(e)
	require.Positive(t, n, e.String())
	return n
}

func TestATaskWalksTheBuiltInPipelineToDone(t *testing.T) {
	st, m := begin(t)

	assert.Equal(t, "design", st.Tasks["T-1"].Step)
	for _, step := range []struct{ event, want string }{
		{"DONE", "design-review"}, {"DONE", "approval"}, {"APPROVED", "prepare"}, {"DONE", "tests"}, {"DONE", "development"}, {"DONE", "review"},
		{"PASS", "qa"}, {"PASS", "ci"}, {"PASS", "landing"}, {"LANDED", "done"},
	} {
		task, err := st.Advance("T-1", step.event, m, nil)
		require.NoError(t, err)
		assert.Equal(t, step.want, task.Step)
	}
	_, err := st.Advance("T-1", "PASS", m, nil)
	assert.ErrorContains(t, err, "the task ended at done")
}

func TestTriageSendsCodeFindingsToDevelopmentAndTestFindingsToTests(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	assert.Equal(t, "development", walk(t, st, m, "NEEDS_FIX", "FIX").Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE").Step)
	assert.Equal(t, "tests", walk(t, st, m, "NEEDS_FIX", "FIX_TESTS").Step)
	assert.Equal(t, "development", walk(t, st, m, "DONE").Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE").Step)
}

func TestFindingsLoopUntilTheLimitStopsForTheOwnerWhoseDecisionStartsItAnew(t *testing.T) {
	st, m := begin(t)
	n := limit(t, m, fix)

	walk(t, st, m, toReview...)
	for range n {
		walk(t, st, m, "NEEDS_FIX", "FIX", "DONE")
	}
	task := walk(t, st, m, "NEEDS_FIX", "FIX")
	assert.Equal(t, "review-gate", task.Step)
	last, ok := task.Last()
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{fix}, m.RanOut(last))

	task = walk(t, st, m, "NEEDS_FIX", "DONE")
	assert.Equal(t, "review", task.Step)
	assert.Zero(t, task.Taken(m)[fix], "the owner's decision starts the limit anew")
	for range n {
		task = walk(t, st, m, "NEEDS_FIX", "FIX", "DONE")
	}
	assert.Equal(t, "review-gate", walk(t, st, m, "NEEDS_FIX", "FIX").Step)
}

func TestTestFindingsLoopUnderTheirOwnLimitUntilTheOwnerSendsThemBackToTests(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	walk(t, st, m, "NEEDS_FIX", "FIX", "DONE")
	for range limit(t, m, fixTests) {
		walk(t, st, m, "NEEDS_FIX", "FIX_TESTS", "DONE", "DONE")
	}
	task := walk(t, st, m, "NEEDS_FIX", "FIX_TESTS")
	assert.Equal(t, "review-gate", task.Step)
	last, ok := task.Last()
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{fixTests}, m.RanOut(last))

	task = walk(t, st, m, "FIX_TESTS")
	assert.Equal(t, "tests", task.Step)
	assert.Zero(t, task.Taken(m)[fixTests], "the owner's decision starts the limit anew")
	assert.Zero(t, task.Taken(m)[fix], "the owner's decision starts the limit anew")
	assert.Equal(t, "tests", walk(t, st, m, "DONE", "DONE", "NEEDS_FIX", "FIX_TESTS").Step)
}

func TestTriageRedesignStopsForTheOwner(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	assert.Equal(t, "review-triage", walk(t, st, m, "NEEDS_FIX").Step)
	assert.Equal(t, "review-gate", walk(t, st, m, "REDESIGN").Step)
	assert.Equal(t, "design", walk(t, st, m, "REDESIGN").Step)
}

func TestADesignThatDoesNotFitStopsForTheOwner(t *testing.T) {
	for _, events := range [][]string{
		{"DONE", "DONE", "APPROVED", "DONE", "DESIGN_DOES_NOT_FIT"},
		{"DONE", "DONE", "APPROVED", "DONE", "DONE", "DESIGN_DOES_NOT_FIT"},
	} {
		st, m := begin(t)

		assert.Equal(t, "review-gate", walk(t, st, m, events...).Step, events)
		assert.Equal(t, "design", walk(t, st, m, "REDESIGN").Step, events)
	}
}

func TestAFailedQAStartsTheTestsOverWithReview(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	task := walk(t, st, m, "PASS", "FAIL")
	assert.Equal(t, "tests", task.Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE", "DONE").Step)

	failsLeftAfterTheFirst := limit(t, m, qaFail) - 1
	for range failsLeftAfterTheFirst {
		walk(t, st, m, "PASS", "FAIL", "DONE", "DONE")
	}
	task = walk(t, st, m, "PASS", "FAIL")
	assert.Equal(t, "qa-gate", task.Step)

	assert.Equal(t, "tests", walk(t, st, m, "NEEDS_FIX").Step)
}

func TestEachPhaseEndsATaskItsOwnWay(t *testing.T) {
	for _, c := range []struct {
		events []string
		want   string
	}{
		{[]string{"DONE", "DONE", "REJECTED"}, "rejected"},
		{[]string{"DONE", "DONE", "APPROVED", "DONE", "DESIGN_DOES_NOT_FIT", "REJECTED"}, "rejected"},
		{[]string{"DONE", "DONE", "APPROVED", "DONE", "DONE", "DESIGN_DOES_NOT_FIT", "ABANDONED"}, "abandoned"},
		{[]string{"DONE", "DONE", "APPROVED", "DONE", "DONE", "DONE", "PASS", "FAIL", "DONE", "DONE", "PASS", "FAIL", "DONE", "DONE", "PASS", "FAIL", "DONE", "DONE", "PASS", "FAIL", "ABANDONED"}, "abandoned"},
	} {
		st, m := begin(t)

		assert.Equal(t, c.want, walk(t, st, m, c.events...).Step, c.events)
	}
}

func TestAnEventTheStepDoesNotTakeIsRefused(t *testing.T) {
	st, m := begin(t)

	_, err := st.Advance("T-1", "PASS", m, nil)

	assert.ErrorContains(t, err, `design takes DONE, not "PASS"`)
	assert.Equal(t, "design", st.Tasks["T-1"].Step)
}

func TestEveryStepIsTimedFromEntryToEvent(t *testing.T) {
	st, m := pipeline.NewState(nil), builtin(t)
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	st.Tasks["T-1"] = pipeline.Start(m, st.Now())

	task := walk(t, st, m, "DONE", "DONE", "APPROVED", "DONE")

	require.Len(t, task.Visits, 5)
	assert.Equal(t, pipeline.Visit{Step: "design", Round: 1, Entered: clock.Add(-4 * time.Minute), Left: clock.Add(-3 * time.Minute), Outcome: "DONE"}, task.Visits[0])
	assert.Equal(t, pipeline.Visit{Step: "tests", Round: 1, Entered: clock}, task.Visits[4])
}

func TestFindReturnsTheTaskAndRefusesAnUnknownOne(t *testing.T) {
	known := &pipeline.Task{Step: "design", Round: 1}
	st := pipeline.NewState(map[string]*pipeline.Task{"T-1": known})

	got, err := st.Find("T-1")
	require.NoError(t, err)
	assert.Same(t, known, got)

	got, err = st.Find("T1")
	assert.Nil(t, got)
	assert.EqualError(t, err, "task T1 does not exist")
	assert.Len(t, st.Tasks, 1, "a lookup brings no task into being")
}

func TestAdvanceRefusesAnUnknownTaskLikeFind(t *testing.T) {
	st := pipeline.NewState(nil)

	_, err := st.Advance("T-1", "DONE", builtin(t), nil)

	assert.EqualError(t, err, "task T-1 does not exist")
	assert.Empty(t, st.Tasks)
}

func TestAnEmptyTaskIDIsRefusedWhateverTheStateHolds(t *testing.T) {
	st := pipeline.NewState(map[string]*pipeline.Task{"": {Step: "design", Round: 1}})

	assert.EqualError(t, pipeline.CheckID(""), "the task ID is empty")
	assert.NoError(t, pipeline.CheckID("T-1"))
	got, err := st.Find("")
	assert.Nil(t, got)
	assert.EqualError(t, err, "the task ID is empty")
	_, err = st.Advance("", "DONE", builtin(t), nil)
	assert.EqualError(t, err, "the task ID is empty")
}

func TestATaskIDThatIsNotOnePathSegmentIsRefusedWhateverTheStateHolds(t *testing.T) {
	m := ownPipeline(t)
	bad := []string{"..", ".", "-h", "../x", "a/b", `a\b`, `a"b`, "a'b", "a`b", "a\nb"}
	tasks := map[string]*pipeline.Task{}
	for _, id := range bad {
		tasks[id] = &pipeline.Task{Step: "write", Round: 1}
	}
	st := pipeline.NewState(tasks)

	for _, ok := range []string{"T-1", "33", "feat.1"} {
		assert.NoError(t, pipeline.CheckID(ok), ok)
	}
	for _, id := range bad {
		assert.Error(t, pipeline.CheckID(id), "%q", id)
		got, err := st.Find(id)
		assert.Nil(t, got, "%q", id)
		assert.Error(t, err, "%q", id)
		_, err = st.Advance(id, "DONE", m, nil)
		assert.Error(t, err, "%q", id)
		assert.Equal(t, "write", st.Tasks[id].Step, "%q: a refusal leaves the task where it stands", id)
	}
}

func ownPipeline(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte(`models: [m]
roles:
  worker: {assignment: write}
  checker: {assignment: check}
pipeline:
  initial: write
  states:
    write: {meta: {roles: [worker]}, on: {DONE: check}}
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: write, guard: {type: limit, params: {max: 3}}}
          - done
    done: {type: final}
`), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

func TestATaskIsUntouchedWhileItStandsAtTheStepItWasCreatedAt(t *testing.T) {
	m := ownPipeline(t)
	st := pipeline.NewState(map[string]*pipeline.Task{"T-1": pipeline.Start(m, time.Now())})

	assert.True(t, st.Tasks["T-1"].Untouched())

	task, err := st.Advance("T-1", "DONE", m, nil)
	require.NoError(t, err)
	assert.False(t, task.Untouched(), "an event moved it")

	task, err = st.Advance("T-1", "FAIL", m, nil)
	require.NoError(t, err)
	require.Equal(t, st.Tasks["T-1"].Visits[0].Step, task.Step, "back at the first step")
	assert.False(t, task.Untouched(), "its history is longer than one visit")

	ended := &pipeline.Task{Step: "done", Visits: []pipeline.Visit{{Step: "write", Round: 1, Outcome: "DONE"}}}
	assert.False(t, ended.Untouched(), "its one visit has an outcome")
}

func TestARedCIStartsTheTestsOverAndStopsForTheOwnerAtLandingWhenItsLimitRunsOut(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	assert.Equal(t, "ci", walk(t, st, m, "PASS", "PASS").Step)
	for range limit(t, m, ciFail) {
		assert.Equal(t, "tests", walk(t, st, m, "FAIL").Step)
		assert.Equal(t, "ci", walk(t, st, m, "DONE", "DONE", "PASS", "PASS").Step)
	}
	task := walk(t, st, m, "FAIL")

	assert.Equal(t, "landing", task.Step)
	last, ok := task.Last()
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{ciFail}, m.RanOut(last))
}

func TestTheOwnersRemarksAtLandingSendTheTaskBackToTests(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	assert.Equal(t, "landing", walk(t, st, m, "PASS", "PASS", "PASS").Step)

	assert.Equal(t, "tests", walk(t, st, m, "NEEDS_FIX").Step)
}

// shipping is a workflow of its own: write, review and qa work on the branch, a deploy does not, ci and landing do;
// the owner's gate decides what review found.
func shipping(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte(`models: [m]
roles:
  worker: {assignment: write}
  checker: {assignment: check}
pipeline:
  initial: write
  states:
    write: {meta: {roles: [worker], branch: true}, on: {DONE: review}}
    review: {meta: {roles: [checker], branch: true}, on: {PASS: qa, NEEDS_FIX: gate}}
    gate: {meta: {by: owner, branch: true}, on: {PASS: qa, NEEDS_FIX: write}}
    qa: {meta: {roles: [checker], branch: true}, on: {PASS: deploy, FAIL: [{target: write, guard: {type: limit, params: {max: 3}}}, gate]}}
    deploy: {meta: {by: orchestrator}, on: {DONE: ci}}
    ci: {meta: {roles: [checker], branch: true}, on: {PASS: landing, FAIL: [{target: write, guard: {type: limit, params: {max: 3}}}, gate]}}
    landing: {meta: {by: owner, branch: true}, on: {LANDED: done}}
    done: {type: final}
`), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

var (
	commitA = strings.Repeat("a", 40)
	commitB = strings.Repeat("b", 40)
	commitC = strings.Repeat("c", 40)
)

// branch is a working tree whose HEAD the test moves; its head is what the engine is given.
type branch struct {
	at    string
	err   error
	calls int
}

func (b *branch) head() (string, error) {
	b.calls++
	return b.at, b.err
}

func shipped(t *testing.T) (*pipeline.State, *machine.Machine, *branch) {
	t.Helper()
	st, m := pipeline.NewState(nil), shipping(t)
	st.Tasks["T-1"] = pipeline.Start(m, st.Now())
	return st, m, &branch{at: commitA}
}

func advance(t *testing.T, st *pipeline.State, m *machine.Machine, b *branch, events ...string) *pipeline.Task {
	t.Helper()
	task := st.Tasks["T-1"]
	for _, event := range events {
		var err error
		task, err = st.Advance("T-1", event, m, b.head)
		require.NoError(t, err, event)
	}
	return task
}

func TestPassOnTheCommitThatWasVerifiedBeforeIsAcceptedAllTheWayToLanding(t *testing.T) {
	st, m, b := shipped(t)

	task := advance(t, st, m, b, "DONE", "PASS", "PASS", "DONE", "PASS")

	assert.Equal(t, "landing", task.Step)
	assert.Equal(t, commitA, task.VerifiedCommit(m))
	var commits []string
	for _, v := range task.History() {
		commits = append(commits, v.Commit)
	}
	assert.Equal(t, []string{commitA, commitA, commitA, "", commitA}, commits)
	assert.Equal(t, "done", advance(t, st, m, b, "LANDED").Step)
}

func TestPassOnAnotherCommitIsRefusedNamingBothAndTheOtherEventsAndLeavesTheTaskWhereItStands(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "PASS")
	b.at = commitB
	before := *st.Tasks["T-1"]
	before.Visits = append([]pipeline.Visit(nil), before.Visits...)

	_, err := st.Advance("T-1", "PASS", m, b.head)

	require.Error(t, err)
	assert.ErrorContains(t, err, "PASS at qa")
	assert.ErrorContains(t, err, "bbbbbbb")
	assert.ErrorContains(t, err, "aaaaaaa")
	assert.ErrorContains(t, err, "FAIL")
	assert.Equal(t, before, *st.Tasks["T-1"], "a refusal changes nothing")

	b.at = commitA
	assert.Equal(t, "deploy", advance(t, st, m, b, "PASS").Step, "back at the verified commit, the PASS is accepted")
}

func TestAnotherEventEndsAStepOnAMovedBranchAndRecordsTheCommitItEndedAt(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "PASS")
	b.at = commitB

	task := advance(t, st, m, b, "FAIL")

	assert.Equal(t, "write", task.Step)
	assert.Equal(t, commitB, task.History()[2].Commit)
	assert.Empty(t, task.VerifiedCommit(m), "a failed step verifies nothing")
}

func TestAStepWithoutABranchBetweenTwoThatVerifyKeepsTheCommitVerified(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "PASS", "PASS")
	callsBefore := b.calls
	b.at = commitB

	task := advance(t, st, m, b, "DONE")

	assert.Equal(t, callsBefore, b.calls, "a step without a branch asks nothing of the working tree")
	assert.Equal(t, "ci", task.Step)
	assert.Empty(t, task.History()[3].Commit)
	assert.Equal(t, commitA, task.VerifiedCommit(m))
	_, err := st.Advance("T-1", "PASS", m, b.head)
	require.Error(t, err)
	assert.ErrorContains(t, err, "PASS at ci")
	assert.ErrorContains(t, err, "bbbbbbb")
	assert.ErrorContains(t, err, "aaaaaaa")
	assert.ErrorContains(t, err, "FAIL")
}

func TestAStepThatEndedWithDoneLeavesNothingVerifiedSoTheNextPassOnAnotherCommitIsAccepted(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "PASS", "FAIL")
	b.at = commitB

	task := advance(t, st, m, b, "DONE", "PASS")

	assert.Equal(t, "qa", task.Step)
	assert.Equal(t, commitB, task.VerifiedCommit(m))
}

func TestAStepThatEndedWithAnotherEventThanPassLeavesNothingVerifiedForTheOwnersPass(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "NEEDS_FIX")
	b.at = commitB

	task := advance(t, st, m, b, "PASS")

	assert.Equal(t, "qa", task.Step, "the owner's PASS verifies the commit the branch stands at")
	assert.Equal(t, commitB, task.VerifiedCommit(m))
}

func TestWithoutAHeadNothingIsComparedOrRecorded(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "PASS")
	var task *pipeline.Task

	for _, event := range []string{"PASS", "DONE", "PASS", "LANDED"} {
		var err error
		task, err = st.Advance("T-1", event, m, nil)
		require.NoError(t, err, event)
	}

	assert.Equal(t, "done", task.Step)
	for _, v := range task.History()[2:] {
		assert.Empty(t, v.Commit, v.Step)
	}
}

func TestAHeadThatFailsRefusesPassAndLeavesTheTaskWhereItStands(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE")
	b.err = errors.New("fatal: not a git repository")

	_, err := st.Advance("T-1", "PASS", m, b.head)

	assert.ErrorContains(t, err, "fatal: not a git repository")
	assert.Equal(t, "review", st.Tasks["T-1"].Step)
	assert.Empty(t, st.Tasks["T-1"].History()[1:], "the step did not end")
}

func TestAHeadThatFailsDoesNotRefuseAnyOtherEventAndTheCommitStaysEmpty(t *testing.T) {
	st, m, b := shipped(t)
	advance(t, st, m, b, "DONE", "PASS", "PASS", "DONE", "PASS")
	b.err = errors.New("fatal: cannot change to the removed working tree")

	task, err := st.Advance("T-1", "LANDED", m, b.head)

	require.NoError(t, err, "a task leaves landing after its working tree is gone")
	assert.Equal(t, "done", task.Step)
	last := task.History()[len(task.History())-1]
	assert.Equal(t, "landing", last.Step)
	assert.Equal(t, "LANDED", last.Outcome)
	assert.Empty(t, last.Commit)
}

func TestAnEventTheStepDoesNotTakeIsRefusedBeforeTheWorkingTreeIsAsked(t *testing.T) {
	st, m, b := shipped(t)
	b.err = errors.New("no working tree")

	_, err := st.Advance("T-1", "PASS", m, b.head)

	assert.ErrorContains(t, err, `write takes DONE, not "PASS"`)
	assert.NotContains(t, err.Error(), "no working tree")
	assert.Zero(t, b.calls)
}

func TestVerifiedCommitIsTheCommitOfTheNearestBranchStepThatEndedWithPass(t *testing.T) {
	m := shipping(t)
	ended := func(step, outcome, commit string) pipeline.Visit {
		return pipeline.Visit{Step: step, Round: 1, Entered: time.Now(), Left: time.Now(), Outcome: outcome, Commit: commit}
	}
	open := pipeline.Visit{Step: "ci", Round: 1, Entered: time.Now()}
	for name, c := range map[string]struct {
		visits []pipeline.Visit
		want   string
	}{
		"a task that has ended no step": {[]pipeline.Visit{{Step: "write", Round: 1, Entered: time.Now()}}, ""},
		"a PASS":                        {[]pipeline.Visit{ended("qa", "PASS", commitA), open}, commitA},
		"the latest of two PASSes":      {[]pipeline.Visit{ended("review", "PASS", commitA), ended("qa", "PASS", commitB), open}, commitB},
		"a step without a branch skipped": {
			[]pipeline.Visit{ended("qa", "PASS", commitA), ended("deploy", "DONE", ""), open}, commitA,
		},
		"a DONE after the PASS":  {[]pipeline.Visit{ended("qa", "PASS", commitA), ended("write", "DONE", commitB), open}, ""},
		"a FAIL after the PASS":  {[]pipeline.Visit{ended("review", "PASS", commitA), ended("qa", "FAIL", commitB), open}, ""},
		"a NEEDS_FIX after PASS": {[]pipeline.Visit{ended("review", "PASS", commitA), ended("gate", "NEEDS_FIX", commitB), open}, ""},
		"a PASS with no commit stored (history of an older version) ends the search": {
			[]pipeline.Visit{ended("review", "PASS", commitA), ended("qa", "PASS", ""), open}, "",
		},
		"an older version's visits": {[]pipeline.Visit{ended("write", "DONE", ""), ended("review", "PASS", ""), open}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			task := &pipeline.Task{Step: "ci", Round: 1, Visits: c.visits}

			assert.Equal(t, c.want, task.VerifiedCommit(m))
		})
	}
}

func TestHistoryIsTheEndedVisitsOldestFirstWithTheirRoundOutcomeAndCommit(t *testing.T) {
	st, m, b := shipped(t)
	assert.Empty(t, st.Tasks["T-1"].History(), "a task that has ended no step has no history")

	advance(t, st, m, b, "DONE")
	b.at = commitB
	advance(t, st, m, b, "NEEDS_FIX", "NEEDS_FIX")
	b.at = commitC
	task := advance(t, st, m, b, "DONE", "PASS")

	type line struct {
		Step    string
		Round   int
		Outcome string
		Commit  string
	}
	var got []line
	for _, v := range task.History() {
		got = append(got, line{v.Step, v.Round, v.Outcome, v.Commit})
	}
	assert.Equal(t, []line{
		{"write", 1, "DONE", commitA},
		{"review", 1, "NEEDS_FIX", commitB},
		{"gate", 1, "NEEDS_FIX", commitB},
		{"write", 2, "DONE", commitC},
		{"review", 2, "PASS", commitC},
	}, got)
	assert.Equal(t, "qa", task.Step, "the step the task stands at is not in its history")
	assert.Len(t, task.Visits, 6, "History selects from the visits and leaves them as they are")
}
