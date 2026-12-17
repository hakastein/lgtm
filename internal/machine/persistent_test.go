package machine_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
)

const nestedGroups = `
initial: top
states:
  top:
    meta: {roles: [maker], persistent: task}
    on: {DONE: outer}
  outer:
    initial: make
    states:
      make:
        meta: {roles: [maker], persistent: group}
        on: {DONE: inner, AGAIN: again}
      inner:
        initial: polish
        states:
          polish:
            meta: {roles: [maker], persistent: group}
            on: {DONE: gate, LOOP: inner_again, RESET: outer_again}
          gate:
            meta: {by: owner}
            on: {MORE: polish, BACK: back}
          back: {type: final}
          inner_again: {type: final}
          outer_again: {type: final}
        on:
          back: ask
          inner_again:
            - {target: inner, guard: {type: limit, params: {max: 5}}}
            - ok
          outer_again: again
      ask:
        meta: {by: owner}
        on: {REDO: make, ENTER: inner, AGAIN: again, OK: ok}
      again: {type: final}
      ok: {type: final}
    on:
      again:
        - {target: outer, guard: {type: limit, params: {max: 5}}}
        - end
      ok: end
  end: {type: final}
`

func TestPersistentConstantsAndMetaDecoding(t *testing.T) {
	assert.Equal(t, "group", machine.PersistentGroup)
	assert.Equal(t, "task", machine.PersistentTask)

	m := parse(t, nestedGroups)

	top, ok := m.State("top")
	require.True(t, ok)
	require.NotNil(t, top.Meta.Persistent)
	assert.Equal(t, machine.PersistentTask, *top.Meta.Persistent)

	makeStep, ok := m.State("make")
	require.True(t, ok)
	require.NotNil(t, makeStep.Meta.Persistent)
	assert.Equal(t, machine.PersistentGroup, *makeStep.Meta.Persistent)

	ask, ok := m.State("ask")
	require.True(t, ok)
	assert.Nil(t, ask.Meta.Persistent)

	explicit := parse(t, `
initial: a
states:
  a:
    meta: {roles: [maker], persistent: null}
    on: {DONE: b}
  b:
    meta: {roles: [maker], persistent: ""}
    on: {DONE: done}
  done: {type: final}
`)
	stepNull, ok := explicit.State("a")
	require.True(t, ok)
	assert.Nil(t, stepNull.Meta.Persistent)

	stepEmpty, ok := explicit.State("b")
	require.True(t, ok)
	require.NotNil(t, stepEmpty.Meta.Persistent)
	assert.Equal(t, "", *stepEmpty.Meta.Persistent)
}

func TestGroupReturnsInnermostGroupOrEmptyAtTop(t *testing.T) {
	m := parse(t, nestedGroups)

	assert.Empty(t, m.Group("top"))
	assert.Empty(t, m.Group("outer"))
	assert.Empty(t, m.Group("end"))
	assert.Equal(t, "outer", m.Group("make"))
	assert.Equal(t, "outer", m.Group("ask"))
	assert.Equal(t, "outer", m.Group("inner"))
	assert.Equal(t, "inner", m.Group("polish"))
	assert.Equal(t, "inner", m.Group("gate"))
	assert.Empty(t, m.Group("unknown"))
}

func TestLeavesReportsGroupExitAndReentry(t *testing.T) {
	m := parse(t, nestedGroups)

	t.Run("staying within a group does not leave it", func(t *testing.T) {
		assert.False(t, m.Leaves(machine.Move{From: "polish", Event: "DONE", To: "gate"}, "inner", nil))
		assert.False(t, m.Leaves(machine.Move{From: "gate", Event: "MORE", To: "polish"}, "inner", nil))
		assert.False(t, m.Leaves(machine.Move{From: "polish", Event: "DONE", To: "gate"}, "outer", nil))
		assert.False(t, m.Leaves(machine.Move{From: "ask", Event: "REDO", To: "make"}, "outer", nil))
	})

	t.Run("entering and leaving an inner group does not leave the outer group", func(t *testing.T) {
		assert.False(t, m.Leaves(machine.Move{From: "make", Event: "DONE", To: "polish"}, "outer", nil))
		assert.False(t, m.Leaves(machine.Move{From: "gate", Event: "BACK", To: "ask"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "gate", Event: "BACK", To: "ask"}, "inner", nil))
	})

	t.Run("leaving a group to an outside state leaves it", func(t *testing.T) {
		assert.True(t, m.Leaves(machine.Move{From: "ask", Event: "OK", To: "end"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "ask", Event: "OK", To: "end"}, "inner", nil))
	})

	t.Run("a transition of a group back into itself leaves the group", func(t *testing.T) {
		assert.True(t, m.Leaves(machine.Move{From: "make", Event: "AGAIN", To: "make"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "ask", Event: "AGAIN", To: "make"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "polish", Event: "LOOP", To: "polish"}, "inner", nil))
		assert.False(t, m.Leaves(machine.Move{From: "polish", Event: "LOOP", To: "polish"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "polish", Event: "RESET", To: "make"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "polish", Event: "RESET", To: "make"}, "inner", nil))
	})

	t.Run("a transition of an enclosing group back into an inner group leaves the inner group too", func(t *testing.T) {
		reenterInner := parse(t, `
initial: outer
states:
  outer:
    initial: inner
    states:
      inner:
        initial: polish
        states:
          polish: {meta: {roles: [maker], persistent: group}, on: {OUT: out}}
          out: {type: final}
        on: {out: mid}
      mid: {meta: {by: owner}, on: {AGAIN: again, DONE: done}}
      again: {type: final}
      done: {type: final}
    on:
      again:
        - {target: outer, guard: {type: limit, params: {max: 5}}}
        - end
      done: end
  end: {type: final}
`)
		mv := machine.Move{From: "mid", Event: "AGAIN", To: "polish"}
		assert.True(t, reenterInner.Leaves(mv, "outer", nil))
		assert.True(t, reenterInner.Leaves(mv, "inner", nil))
	})

	t.Run("a move not in the machine counts by the step it entered", func(t *testing.T) {
		assert.False(t, m.Leaves(machine.Move{From: "removed", Event: "FORCE", To: "make"}, "outer", nil))
		assert.False(t, m.Leaves(machine.Move{From: "make", Event: "FORCE", To: "polish"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "make", Event: "FORCE", To: "top"}, "outer", nil))
		assert.True(t, m.Leaves(machine.Move{From: "make", Event: "FORCE", To: "removed"}, "outer", nil))
	})

	t.Run("repeated move uses taken counts to tell inner loop from group reentry", func(t *testing.T) {
		ambiguous := parse(t, `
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
		require.Empty(t, ambiguous.Validate(anyRole))

		mv := machine.Move{From: "work", Event: "RETRY", To: "work"}
		direct := machine.Edge{From: "work", Event: "RETRY", To: "work"}
		spent := map[machine.Edge]int{direct: 1}

		assert.False(t, ambiguous.Leaves(mv, "g", map[machine.Edge]int{}))
		assert.True(t, ambiguous.Leaves(mv, "g", spent))

		edges, ok := ambiguous.Edges(mv, map[machine.Edge]int{})
		require.True(t, ok)
		assert.Equal(t, []machine.Edge{direct}, edges)

		edges, ok = ambiguous.Edges(mv, spent)
		require.True(t, ok)
		assert.Equal(t, []machine.Edge{
			{From: "work", Event: "RETRY", To: "reset"},
			{From: "g", Event: "reset", To: "g"},
		}, edges)
	})
}

func TestValidateAcceptsValidPersistentSettings(t *testing.T) {
	m := parse(t, nestedGroups)
	assert.Empty(t, m.Validate(anyRole))
}

func TestValidateRefusesInvalidPersistentWithFullStatePaths(t *testing.T) {
	m := parse(t, `
initial: top
states:
  top:
    meta: {roles: [maker], persistent: group}
    on: {DONE: grp}
  grp:
    initial: badval
    meta: {persistent: task}
    states:
      badval:
        meta: {roles: [maker], persistent: always}
        on: {DONE: emptyval}
      emptyval:
        meta: {roles: [maker], persistent: ""}
        on: {DONE: owner_step}
      owner_step:
        meta: {by: owner, persistent: task}
        on: {DONE: orch_step}
      orch_step:
        meta: {by: orchestrator, persistent: group}
        on: {DONE: nested_grp}
      nested_grp:
        initial: inner_step
        meta: {roles: [maker], persistent: group}
        states:
          inner_step:
            meta: {roles: [maker], persistent: group}
            on: {DONE: inner_exit}
          inner_exit: {type: final, meta: {persistent: group}}
        on: {inner_exit: grp_exit}
      grp_exit: {type: final, meta: {roles: [maker], persistent: task}}
    on: {grp_exit: empty_grp}
  empty_grp:
    initial: empty_inner
    meta: {persistent: ""}
    states:
      empty_inner:
        meta: {roles: [maker]}
        on: {DONE: empty_out}
      empty_out: {type: final}
    on: {empty_out: end}
  end: {type: final, meta: {persistent: task}}
  end_with_roles: {type: final, meta: {roles: [maker], persistent: task}}
  end_empty: {type: final, meta: {persistent: ""}}
`)

	problems := m.Validate(anyRole)
	for _, statePath := range []string{
		"pipeline.states.top",
		"pipeline.states.grp",
		"pipeline.states.grp.states.badval",
		"pipeline.states.grp.states.emptyval",
		"pipeline.states.grp.states.owner_step",
		"pipeline.states.grp.states.orch_step",
		"pipeline.states.grp.states.nested_grp",
		"pipeline.states.grp.states.nested_grp.states.inner_exit",
		"pipeline.states.grp.states.grp_exit",
		"pipeline.states.empty_grp",
		"pipeline.states.end",
		"pipeline.states.end_with_roles",
		"pipeline.states.end_empty",
	} {
		var matched []string
		for _, p := range problems {
			if strings.Contains(p, "persistent") &&
				(strings.HasPrefix(p, statePath+".meta") || strings.HasPrefix(p, statePath+" ") || strings.HasPrefix(p, statePath+":")) {
				matched = append(matched, p)
			}
		}
		assert.NotEmpty(t, matched, "expected persistent refusal at %s; got: %v", statePath, problems)
	}
	assert.Empty(t, problemsAbout(problems, "pipeline.states.grp.states.nested_grp.states.inner_step", "persistent"))
	assert.Empty(t, problemsAbout(problems, "pipeline.states.empty_grp.states.empty_inner", "persistent"))
}
