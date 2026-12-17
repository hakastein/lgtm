package pipeline_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
)

func loadMachine(t *testing.T, doc string) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte(doc), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

func visitRefs(visits []pipeline.Visit) []string {
	out := make([]string, len(visits))
	for i, v := range visits {
		out[i] = fmt.Sprintf("%s/%d", v.Step, v.Round)
	}
	return out
}

const persistentGroupsWorkflow = `models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  maker: {assignment: make}
  judge: {assignment: judge}
pipeline:
  initial: outer
  states:
    outer:
      initial: draft
      states:
        draft:
          meta: {roles: [maker], persistent: group}
          on: {DONE: build, TO_INNER: inner, AGAIN: again}
        build:
          meta: {roles: [maker], persistent: group}
          on: {DONE: check, AGAIN: again}
        check:
          meta: {roles: [judge], persistent: group}
          on:
            PASS: ok
            FIX:
              - {target: build, guard: {type: limit, params: {max: 5}}}
              - ask
            INNER: inner
        inner:
          initial: polish
          states:
            polish:
              meta: {roles: [maker], persistent: group}
              on: {DONE: gate, LOOP: inner_again}
            gate:
              meta: {by: owner}
              on: {MORE: polish, BACK: back}
            back: {type: final}
            inner_again: {type: final}
          on:
            back: ask
            inner_again:
              - {target: inner, guard: {type: limit, params: {max: 5}}}
              - ok
        ask:
          meta: {by: owner}
          on: {REDO: draft, FIX: build, ENTER: inner, AGAIN: again, OK: ok}
        again: {type: final}
        ok: {type: final}
      on:
        again:
          - {target: outer, guard: {type: limit, params: {max: 5}}}
          - end
        ok: verify
    verify:
      initial: qa
      states:
        qa:
          meta: {roles: [judge]}
          on:
            PASS: passed
            FAIL:
              - {target: failed, guard: {type: limit, params: {max: 5}}}
              - qa_gate
        qa_gate:
          meta: {by: owner}
          on: {PASS: passed, FAIL: failed}
        passed: {type: final}
        failed: {type: final}
      on: {passed: end, failed: outer}
    end: {type: final}
`

func TestContinuesWithinAGroupAndStopsAfterLeavingOrReenteringIt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		role   string
		events []string
		want   []string
	}{
		{
			name:   "first visit has nothing to continue",
			role:   "maker",
			events: nil,
			want:   []string{},
		},
		{
			name:   "shares agent across two steps of the same group newest first",
			role:   "maker",
			events: []string{"DONE", "DONE", "FIX"},
			want:   []string{"build/1", "draft/1"},
		},
		{
			name:   "skips visits that seat a different role with the same persistence",
			role:   "judge",
			events: []string{"DONE", "DONE", "FIX", "DONE"},
			want:   []string{"check/1"},
		},
		{
			name:   "leaving to another group and returning starts anew",
			role:   "maker",
			events: []string{"DONE", "DONE", "PASS", "FAIL"},
			want:   []string{},
		},
		{
			name:   "after leaving and returning only visits from the new stay continue",
			role:   "maker",
			events: []string{"DONE", "DONE", "PASS", "FAIL", "DONE"},
			want:   []string{"draft/2"},
		},
		{
			name:   "transition of the group back into itself starts anew",
			role:   "maker",
			events: []string{"DONE", "AGAIN"},
			want:   []string{},
		},
		{
			name:   "after a self-transition only visits after it continue",
			role:   "maker",
			events: []string{"DONE", "AGAIN", "DONE"},
			want:   []string{"draft/2"},
		},
		{
			name:   "entering an inner group does not continue the outer group's visits",
			role:   "maker",
			events: []string{"TO_INNER"},
			want:   []string{},
		},
		{
			name:   "staying inside the inner group continues inner visits only",
			role:   "maker",
			events: []string{"TO_INNER", "DONE", "MORE"},
			want:   []string{"polish/1"},
		},
		{
			name:   "self-transition of the inner group resets inner continuation",
			role:   "maker",
			events: []string{"TO_INNER", "LOOP"},
			want:   []string{},
		},
		{
			name:   "returning from inner group to outer group continues outer visits and skips inner visits",
			role:   "maker",
			events: []string{"TO_INNER", "LOOP", "DONE", "BACK", "REDO"},
			want:   []string{"draft/1"},
		},
		{
			name:   "re-entering the inner group after leaving it starts inner anew",
			role:   "maker",
			events: []string{"TO_INNER", "DONE", "BACK", "REDO", "TO_INNER"},
			want:   []string{},
		},
		{
			name:   "outer self-transition after returning from inner resets outer too",
			role:   "maker",
			events: []string{"TO_INNER", "DONE", "BACK", "REDO", "AGAIN"},
			want:   []string{},
		},
		{
			name:   "final state has nothing to continue",
			role:   "maker",
			events: []string{"DONE", "DONE", "PASS", "PASS"},
			want:   []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loadMachine(t, persistentGroupsWorkflow)
			st := pipeline.NewState(nil)
			st.Tasks["T-1"] = pipeline.Start(m, st.Now())
			task := walk(t, st, m, tc.events...)

			assert.Equal(t, tc.want, visitRefs(task.Continues(m, tc.role)))
		})
	}
}

const mixedPersistenceWorkflow = `models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  architect: {assignment: design}
  reviewer: {assignment: review}
pipeline:
  initial: plan
  states:
    plan:
      initial: design
      states:
        design:
          meta: {roles: [architect], persistent: task}
          on: {DONE: review}
        review:
          meta: {roles: [reviewer]}
          on:
            PASS: planned
            CHANGES:
              - {target: design, guard: {type: limit, params: {max: 5}}}
              - planned
        planned: {type: final}
      on: {planned: build}
    build:
      initial: fresh_step
      states:
        fresh_step:
          meta: {roles: [architect]}
          on: {DONE: group_step, TO_TRIAGE: triage}
        group_step:
          meta: {roles: [architect], persistent: group}
          on: {DONE: triage}
        triage:
          meta: {roles: [architect], persistent: task}
          on:
            PASS: ok
            BACK_GROUP:
              - {target: group_step, guard: {type: limit, params: {max: 5}}}
              - ok
            LOOP_BUILD: again
            REDESIGN: redesign
        again: {type: final}
        redesign: {type: final}
        ok: {type: final}
      on:
        again:
          - {target: build, guard: {type: limit, params: {max: 5}}}
          - end
        redesign:
          - {target: plan, guard: {type: limit, params: {max: 5}}}
          - end
        ok: end
    end: {type: final}
`

func TestContinuesAcrossGroupsForTaskAndSkipsMismatchedSteps(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events []string
		step   string
		want   []string
	}{
		{
			name:   "second round of task-persistent step continues the first",
			events: []string{"DONE", "CHANGES"},
			step:   "design",
			want:   []string{"design/1"},
		},
		{
			name:   "step without persistent returns nothing even when role had persistent visits",
			events: []string{"DONE", "PASS"},
			step:   "fresh_step",
			want:   []string{},
		},
		{
			name:   "group-persistent step does not continue task-persistent visits of the same role in the same group",
			events: []string{"DONE", "PASS", "TO_TRIAGE", "BACK_GROUP"},
			step:   "group_step",
			want:   []string{},
		},
		{
			name:   "group-persistent step skips an intervening task-persistent visit in the same group and continues its earlier group visit",
			events: []string{"DONE", "PASS", "DONE", "DONE", "BACK_GROUP"},
			step:   "group_step",
			want:   []string{"group_step/1"},
		},
		{
			name:   "task-persistent step in another group continues earlier task visits and skips fresh and group steps",
			events: []string{"DONE", "CHANGES", "DONE", "PASS", "DONE", "DONE"},
			step:   "triage",
			want:   []string{"design/2", "design/1"},
		},
		{
			name:   "task-persistent step continues across a group self-transition",
			events: []string{"DONE", "PASS", "DONE", "DONE", "LOOP_BUILD", "DONE", "DONE"},
			step:   "triage",
			want:   []string{"triage/1", "design/1"},
		},
		{
			name:   "returning to the first group continues the task-persistent step from the second group newest first",
			events: []string{"DONE", "CHANGES", "DONE", "PASS", "DONE", "DONE", "REDESIGN"},
			step:   "design",
			want:   []string{"triage/1", "design/2", "design/1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loadMachine(t, mixedPersistenceWorkflow)
			st := pipeline.NewState(nil)
			st.Tasks["T-1"] = pipeline.Start(m, st.Now())
			task := walk(t, st, m, tc.events...)

			require.Equal(t, tc.step, task.Step)
			assert.Equal(t, tc.want, visitRefs(task.Continues(m, "architect")))
		})
	}
}

func TestContinuesHandlesRemovedStepsAndMovesAfterPipelineChange(t *testing.T) {
	m := loadMachine(t, persistentGroupsWorkflow)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("unknown move whose target stays inside the group preserves continuation", func(t *testing.T) {
		task := &pipeline.Task{
			Step:  "build",
			Round: 1,
			Visits: []pipeline.Visit{
				{Step: "draft", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "REMOVED_EVENT"},
				{Step: "build", Round: 1, Entered: t0.Add(time.Minute)},
			},
		}

		assert.Equal(t, []string{"draft/1"}, visitRefs(task.Continues(m, "maker")))
	})

	t.Run("unknown move whose target left the group stops group continuation", func(t *testing.T) {
		task := &pipeline.Task{
			Step:  "draft",
			Round: 2,
			Visits: []pipeline.Visit{
				{Step: "draft", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "FORCE"},
				{Step: "qa", Round: 1, Entered: t0.Add(time.Minute), Left: t0.Add(2 * time.Minute), Outcome: "FORCE"},
				{Step: "draft", Round: 2, Entered: t0.Add(2 * time.Minute)},
			},
		}

		assert.Empty(t, task.Continues(m, "maker"))
	})

	t.Run("removed step in history is passed over for task persistence", func(t *testing.T) {
		taskMachine := loadMachine(t, mixedPersistenceWorkflow)
		task := &pipeline.Task{
			Step:  "triage",
			Round: 1,
			Visits: []pipeline.Visit{
				{Step: "design", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"},
				{Step: "deleted-step", Round: 1, Entered: t0.Add(time.Minute), Left: t0.Add(2 * time.Minute), Outcome: "DONE"},
				{Step: "triage", Round: 1, Entered: t0.Add(2 * time.Minute)},
			},
		}

		assert.Equal(t, []string{"design/1"}, visitRefs(task.Continues(taskMachine, "architect")))
	})

	t.Run("removed step in history stops group persistence because the removed step is not in the group", func(t *testing.T) {
		task := &pipeline.Task{
			Step:  "draft",
			Round: 2,
			Visits: []pipeline.Visit{
				{Step: "draft", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"},
				{Step: "deleted-step", Round: 1, Entered: t0.Add(time.Minute), Left: t0.Add(2 * time.Minute), Outcome: "DONE"},
				{Step: "draft", Round: 2, Entered: t0.Add(2 * time.Minute)},
			},
		}

		assert.Empty(t, task.Continues(m, "maker"))
	})

	t.Run("removed current step returns nothing", func(t *testing.T) {
		task := &pipeline.Task{
			Step:  "deleted-step",
			Round: 1,
			Visits: []pipeline.Visit{
				{Step: "draft", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"},
				{Step: "deleted-step", Round: 1, Entered: t0.Add(time.Minute)},
			},
		}

		assert.Empty(t, task.Continues(m, "maker"))
	})
}

func TestContinuesConservativelyResetsOnAmbiguousMoveAndPreservesTaken(t *testing.T) {
	m := loadMachine(t, `models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  maker: {assignment: make}
pipeline:
  initial: g
  states:
    g:
      initial: work
      states:
        work:
          meta: {roles: [maker], persistent: group}
          on:
            RETRY:
              - {target: work, guard: {type: limit, params: {max: 1}}}
              - reset
        reset: {type: final}
      on:
        reset:
          - {target: g, guard: {type: limit, params: {max: 1}}}
          - done
    done: {type: final}
`)
	st := pipeline.NewState(nil)
	st.Tasks["T-1"] = pipeline.Start(m, st.Now())
	direct := machine.Edge{From: "work", Event: "RETRY", To: "work"}

	task := walk(t, st, m, "RETRY")
	assert.Equal(t, "work", task.Step)
	assert.Empty(t, task.Continues(m, "maker"))
	assert.Equal(t, map[machine.Edge]int{direct: 1}, task.Taken(m))

	task = walk(t, st, m, "RETRY")
	assert.Equal(t, "work", task.Step)
	assert.Empty(t, task.Continues(m, "maker"))
	assert.Equal(t, map[machine.Edge]int{direct: 2}, task.Taken(m))

	task = walk(t, st, m, "RETRY")
	assert.Equal(t, "work", task.Step)
	assert.Empty(t, task.Continues(m, "maker"))
	assert.Equal(t, map[machine.Edge]int{direct: 3}, task.Taken(m))
}

func TestContinuesReturnsEmptyWhenRoleIsNotSeatedAtCurrentStep(t *testing.T) {
	t.Run("previously seated persistent task role acting as helper at another persistent task step", func(t *testing.T) {
		m := loadMachine(t, `models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  scribe: {assignment: write}
  lead: {assignment: review, helpers: [scribe]}
pipeline:
  initial: draft
  states:
    draft:
      meta: {roles: [scribe], persistent: task}
      on: {DONE: triage}
    triage:
      meta: {roles: [lead], persistent: task}
      on:
        BACK:
          - {target: draft, guard: {type: limit, params: {max: 2}}}
          - done
        PASS: done
    done: {type: final}
`)
		st := pipeline.NewState(nil)
		st.Tasks["T-1"] = pipeline.Start(m, st.Now())

		task := walk(t, st, m, "DONE")
		assert.Equal(t, "triage", task.Step)
		assert.Empty(t, task.Continues(m, "scribe"))

		task = walk(t, st, m, "BACK")
		assert.Equal(t, "draft", task.Step)
		assert.Equal(t, []string{"draft/1"}, visitRefs(task.Continues(m, "scribe")))
	})

	t.Run("previously seated persistent group role queried at sibling step where it is not seated", func(t *testing.T) {
		m := loadMachine(t, `models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  maker: {assignment: make}
  judge: {assignment: judge, helpers: [maker]}
pipeline:
  initial: g
  states:
    g:
      initial: build
      states:
        build:
          meta: {roles: [maker], persistent: group}
          on: {DONE: check}
        check:
          meta: {roles: [judge], persistent: group}
          on: {PASS: ok}
        ok: {type: final}
      on: {ok: done}
    done: {type: final}
`)
		st := pipeline.NewState(nil)
		st.Tasks["T-1"] = pipeline.Start(m, st.Now())

		task := walk(t, st, m, "DONE")
		assert.Equal(t, "check", task.Step)
		assert.Empty(t, task.Continues(m, "maker"))
	})
}
