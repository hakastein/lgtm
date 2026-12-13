package machine_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/machine"
)

func parse(t *testing.T, doc string) *machine.Machine {
	t.Helper()
	var raw any
	require.NoError(t, yaml.Unmarshal([]byte(doc), &raw))
	data, err := json.Marshal(raw)
	require.NoError(t, err)
	var m machine.Machine
	require.NoError(t, json.Unmarshal(data, &m))
	return &m
}

func anyRole(string) bool { return true }

const loops = `
initial: development
states:
  development:
    meta: {roles: [developer]}
    on: {DONE: review}
  review:
    meta: {roles: [reviewer]}
    on:
      PASS: qa
      NEEDS_FIX:
        - {target: development, guard: {type: limit, params: {max: 2}}}
        - gate
  qa:
    meta: {roles: [qa]}
    on:
      PASS: done
      FAIL:
        - {target: development, guard: {type: limit, params: {max: 1}}}
        - gate
  gate:
    meta: {by: owner}
    on: {PASS: done}
  done: {type: final}
`

func TestATransitionIsATargetAnObjectOrAList(t *testing.T) {
	m := parse(t, loops)

	assert.Equal(t, machine.Transitions{{Target: "review"}}, m.States["development"].On["DONE"])
	assert.Equal(t, machine.Transitions{
		{Target: "development", Guard: &machine.Guard{Type: "limit", Params: machine.Params{Max: 2}}},
		{Target: "gate"},
	}, m.States["review"].On["NEEDS_FIX"])
	assert.Empty(t, m.Validate(anyRole))
}

func TestALimitedTransitionGivesWayOnceItsLimitRunsOut(t *testing.T) {
	m := parse(t, loops)
	back := machine.Edge{From: "review", Event: "NEEDS_FIX", To: "development"}

	next, err := m.Next("review", "NEEDS_FIX", map[machine.Edge]int{back: 1})
	require.NoError(t, err)
	assert.Equal(t, "development", next)

	next, err = m.Next("review", "NEEDS_FIX", map[machine.Edge]int{back: 2})
	require.NoError(t, err)
	assert.Equal(t, "gate", next)
	assert.Equal(t, []machine.Edge{back}, m.RanOut("review", "NEEDS_FIX", "gate"))
	assert.Empty(t, m.RanOut("review", "NEEDS_FIX", "development"))
}

func TestAnEventTheStateDoesNotTakeIsRefused(t *testing.T) {
	m := parse(t, loops)

	_, err := m.Next("review", "DONE", nil)
	assert.EqualError(t, err, `review takes NEEDS_FIX or PASS, not "DONE"`)

	_, err = m.Next("done", "PASS", nil)
	assert.EqualError(t, err, "the task ended at done")
}

func TestALoopThroughSeveralStatesWithoutALimitIsRefused(t *testing.T) {
	m := parse(t, `
initial: design
states:
  design:
    meta: {roles: [architect]}
    on: {DONE: development}
  development:
    meta: {roles: [developer]}
    on: {DONE: review}
  review:
    meta: {roles: [reviewer]}
    on: {PASS: done, NEEDS_FIX: qa}
  qa:
    meta: {roles: [qa]}
    on: {FAIL: design, PASS: done}
  done: {type: final}
`)

	assert.Equal(t, []string{
		"pipeline: the loop design → development → review → qa → design has no limit; give one of its transitions a limit guard",
	}, m.Validate(anyRole))
}

func TestLoopsListEveryCycleWithTheLimitsThatCapIt(t *testing.T) {
	m := parse(t, loops)

	got := m.Loops()

	assert.Equal(t, []machine.Loop{
		{States: []string{"development", "review", "development"},
			Limited: []machine.Edge{{From: "review", Event: "NEEDS_FIX", To: "development"}}},
		{States: []string{"development", "review", "qa", "development"},
			Limited: []machine.Edge{{From: "qa", Event: "FAIL", To: "development"}}},
	}, got)
}

func TestValidateNamesEveryBrokenState(t *testing.T) {
	m := parse(t, `
initial: start
states:
  design:
    meta: {roles: [architect, ghost]}
    on:
      DONE:
        - {target: review, guard: {type: limit, params: {max: 1}}}
      PASS:
        - review
        - nowhere
      FAIL:
        - {target: review, guard: {type: count, params: {max: 0}}}
        - review
  review:
    meta: {roles: [reviewer], by: owner}
  landing: {}
  done: {type: final, on: {PASS: design}}
`)

	assert.ElementsMatch(t, []string{
		`pipeline.initial: "start" is not a state`,
		"pipeline.states.design.meta.roles: ghost is not in roles",
		"pipeline.states.design.on.DONE: the limit to review needs a transition after it, taken once the limit runs out",
		"pipeline.states.design.on.PASS: the transition to review has no guard, so the ones after it are never taken",
		`pipeline.states.design.on.PASS: "nowhere" is not a state`,
		`pipeline.states.design.on.FAIL: guard "count" is not a guard; the guard is limit`,
		"pipeline.states.review.meta has both roles and by",
		"pipeline.states.review has no transitions: a state that ends a task is type: final",
		"pipeline.states.landing.meta needs roles, or by: owner or orchestrator",
		"pipeline.states.landing has no transitions: a state that ends a task is type: final",
		"pipeline.states.done is final: it has no transitions and nobody works at it",
	}, m.Validate(func(name string) bool { return name != "ghost" }))
}

func TestEveryStateIsReachedAndReachesAnEnd(t *testing.T) {
	m := parse(t, `
initial: a
states:
  a:
    meta: {by: orchestrator}
    on: {GO: done, STAY: [{target: b, guard: {type: limit, params: {max: 1}}}, b]}
  b:
    meta: {by: orchestrator}
    on: {GO: b}
  lost:
    meta: {by: orchestrator}
    on: {GO: done}
  done: {type: final}
`)

	assert.ElementsMatch(t, []string{
		"pipeline.states.lost is not reached from a",
		"pipeline.states.b reaches no final state",
		"pipeline: the loop b → b has no limit; give one of its transitions a limit guard",
	}, m.Validate(anyRole))
}

func TestMermaidDrawsTheTaskWithItsCounts(t *testing.T) {
	m := parse(t, loops)
	back := machine.Edge{From: "review", Event: "NEEDS_FIX", To: "development"}

	plain := m.Mermaid("", nil)
	task := m.Mermaid("review", map[machine.Edge]int{back: 1})

	assert.Contains(t, plain, `s1 -.->|"NEEDS_FIX ≤ 2"| s0`)
	assert.Contains(t, plain, "%% loop development → review → qa → development: qa FAIL → development ≤ 1")
	assert.NotContains(t, plain, "class ")
	assert.Contains(t, task, `s1 -.->|"NEEDS_FIX 1 of 2"| s0`)
	assert.Contains(t, task, `s3 -.->|"FAIL 0 of 1"| s0`)
	assert.Contains(t, task, "class s1 current")
	assert.Contains(t, task, `s4(("done"))`)
	assert.Contains(t, task, `s2{{"gate<br/>owner"}}`)
}
