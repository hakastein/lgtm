package machine_test

import (
	"strings"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/machine"
)

func decodeMachine(doc string) (*machine.Machine, error) {
	var raw any
	if err := yaml.Unmarshal([]byte(doc), &raw); err != nil {
		return nil, err
	}
	var m machine.Machine
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:      &m,
		TagName:     "json",
		ErrorUnused: true,
		MatchName:   func(key, field string) bool { return key == field },
		DecodeHook:  machine.TransitionForms,
	})
	if err != nil {
		return nil, err
	}
	if err := dec.Decode(raw); err != nil {
		return nil, err
	}
	return &m, nil
}

func parse(t *testing.T, doc string) *machine.Machine {
	t.Helper()
	m, err := decodeMachine(doc)
	require.NoError(t, err)
	return m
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
	m := parse(t, `
initial: work
states:
  work:
    meta: {roles: [worker]}
    on:
      DONE: check
      RETRY: {target: work, guard: {type: limit, params: {max: 1}}}
  check:
    meta: {roles: [checker]}
    on:
      PASS: {target: done}
      FAIL:
        - {target: work, guard: {type: limit, params: {max: 2}}}
        - gate
  gate:
    meta: {by: owner}
    on: {PASS: done}
  done: {type: final}
`)

	assert.Equal(t, machine.Transitions{{Target: "check"}}, m.States["work"].On["DONE"])
	assert.Equal(t, machine.Transitions{
		{Target: "work", Guard: &machine.Guard{Type: "limit", Params: machine.Params{Max: 1}}},
	}, m.States["work"].On["RETRY"])
	assert.Equal(t, machine.Transitions{{Target: "done"}}, m.States["check"].On["PASS"])
	assert.Equal(t, machine.Transitions{
		{Target: "work", Guard: &machine.Guard{Type: "limit", Params: machine.Params{Max: 2}}},
		{Target: "gate"},
	}, m.States["check"].On["FAIL"])
}

func TestAWrongTransitionNamesItsPath(t *testing.T) {
	for name, tc := range map[string]struct {
		on   string
		want []string
	}{
		"non-transition value": {
			on:   "PASS: 42",
			want: []string{"states[check].on[PASS][0]"},
		},
		"unknown field in object": {
			on:   "PASS: {targt: done}",
			want: []string{"states[check].on[PASS][0]", "has invalid keys: targt"},
		},
		"wrong type inside list item": {
			on:   "FAIL: [{target: work, guard: {type: limit, params: {max: two}}}, gate]",
			want: []string{"states[check].on[FAIL][0].guard.params.max"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeMachine(`
initial: work
states:
  work:
    meta: {roles: [worker]}
    on: {DONE: check}
  check:
    meta: {roles: [checker]}
    on:
      ` + tc.on + `
  gate:
    meta: {by: owner}
    on: {PASS: done}
  done: {type: final}
`)
			require.Error(t, err)
			for _, sub := range tc.want {
				assert.Contains(t, err.Error(), sub)
			}
		})
	}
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
	assert.Equal(t, []machine.Edge{back}, m.RanOut(machine.Move{From: "review", Event: "NEEDS_FIX", To: "gate"}))
	assert.Empty(t, m.RanOut(machine.Move{From: "review", Event: "NEEDS_FIX", To: "development"}))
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
		"pipeline: the loop design → development → review → qa → design has no limit; give one of its transitions a limit guard, or lead it through an owner step",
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
		`pipeline.initial: "start" is not a state at the top of pipeline.states`,
		"pipeline.states.design.meta.roles: ghost is not in roles",
		"pipeline.states.design.on.DONE: the limit to review needs a transition after it, taken once the limit runs out",
		"pipeline.states.design.on.PASS: the transition to review has no guard, so the ones after it are never taken",
		`pipeline.states.design.on.PASS: "nowhere" is not a state`,
		`pipeline.states.design.on.FAIL: guard "count" is not a guard; the guard is limit`,
		"pipeline.states.review.meta has both roles and by",
		"pipeline.states.review has no transitions: a state that ends a task is type: final",
		"pipeline.states.landing.meta needs roles, or by: owner or orchestrator",
		"pipeline.states.landing has no transitions: a state that ends a task is type: final",
		"pipeline.states.done is final: it has no transitions or states and nobody works at it",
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
		"pipeline: the loop b → b has no limit; give one of its transitions a limit guard, or lead it through an owner step",
	}, m.Validate(anyRole))
}

func TestMermaidDrawsTheTaskWithItsCounts(t *testing.T) {
	m := parse(t, loops)
	back := machine.Edge{From: "review", Event: "NEEDS_FIX", To: "development"}

	plain := m.Mermaid("", nil)
	task := m.Mermaid("review", map[machine.Edge]int{back: 1})

	assert.Contains(t, plain, "  s0 ==>|\"DONE\"| s1\n  s0 <-.-|\"NEEDS_FIX ≤ 2\"| s1\n", "the main path is bold, a limited way back dotted")
	assert.Contains(t, plain, "  s1 -->|\"NEEDS_FIX > 2\"| s4\n")
	assert.Contains(t, plain, "  s4 -->|\"PASS\"| s3\n")
	assert.Contains(t, plain, "%% qa FAIL → development ≤ 1 caps the loop development → review → qa → development")
	assert.NotContains(t, plain, "current")
	assert.Contains(t, task, `s0 <-.-|"NEEDS_FIX 1/2"| s1`)
	assert.Contains(t, task, `s0 <-.-|"FAIL 0/1"| s2`)
	assert.Contains(t, task, "class s1 current")
	assert.Contains(t, task, "class s4 owner")
}

const groups = `
initial: plan
states:
  plan:
    initial: design
    states:
      design:
        meta: {roles: [architect]}
        on: {DONE: approval}
      approval:
        meta: {by: owner}
        on: {APPROVED: approved}
      approved: {type: final}
    on: {approved: dev}
  dev:
    initial: development
    meta: {branch: true}
    states:
      development:
        meta: {roles: [developer]}
        on: {DONE: review, DESIGN_DOES_NOT_FIT: redesign}
      review:
        meta: {roles: [reviewer]}
        on:
          PASS: reviewed
          NEEDS_FIX:
            - {target: development, guard: {type: limit, params: {max: 3}}}
            - stuck
      reviewed: {type: final}
      redesign: {type: final}
      stuck: {type: final}
    on:
      reviewed: done
      redesign:
        - {target: plan, guard: {type: limit, params: {max: 2}}}
        - dropped
      stuck: dropped
  done: {type: final}
  dropped: {type: final}
`

func TestAGroupIsEnteredAtItsInitialStepAndLeftThroughItsFinalStates(t *testing.T) {
	m := parse(t, groups)

	assert.Empty(t, m.Validate(anyRole))
	assert.Equal(t, "design", m.Start())
	next, err := m.Next("approval", "APPROVED", nil)
	require.NoError(t, err)
	assert.Equal(t, "development", next)
	assert.True(t, m.Branch("review"))
	assert.False(t, m.Branch("approval"))
	assert.Equal(t, []string{"design", "approval", "development", "review", "dropped", "done"}, m.Order())
}

func TestAWayOutOfAGroupTakesTheGroupsTransitionWithItsLimit(t *testing.T) {
	m := parse(t, groups)
	out := machine.Edge{From: "development", Event: "DESIGN_DOES_NOT_FIT", To: "redesign"}
	redesign := machine.Edge{From: "dev", Event: "redesign", To: "plan"}

	edges, ok := m.Edges(machine.Move{From: "development", Event: "DESIGN_DOES_NOT_FIT", To: "design"}, nil)
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{out, redesign}, edges)

	next, err := m.Next("development", "DESIGN_DOES_NOT_FIT", map[machine.Edge]int{redesign: 1})
	require.NoError(t, err)
	assert.Equal(t, "design", next)
	next, err = m.Next("development", "DESIGN_DOES_NOT_FIT", map[machine.Edge]int{redesign: 2})
	require.NoError(t, err)
	assert.Equal(t, "dropped", next)
	assert.Equal(t, []machine.Edge{redesign}, m.RanOut(machine.Move{From: "development", Event: "DESIGN_DOES_NOT_FIT", To: "dropped"}))
}

func TestATransitionStaysInItsGroup(t *testing.T) {
	m := parse(t, groups)
	m.States["dev"].States["review"].On["PASS"] = machine.Transitions{{Target: "done"}}

	assert.Contains(t, m.Validate(anyRole),
		"pipeline.states.dev.states.review.on.PASS: done is not in the same group; a group is left through its final states")
}

func TestAGroupNamesWhereEachOfItsFinalStatesLeads(t *testing.T) {
	m := parse(t, groups)
	delete(m.States["dev"].On, "stuck")
	m.States["dev"].On["passed"] = machine.Transitions{{Target: "done"}}

	assert.Subset(t, m.Validate(anyRole), []string{
		"pipeline.states.dev.on.stuck: the group needs a transition for its final state stuck",
		"pipeline.states.dev.on.passed: passed is not a final state of the group; a group's transitions are named by them",
	})
}

func TestALoopThroughAGroupsWayOutNeedsALimit(t *testing.T) {
	m := parse(t, groups)
	m.States["dev"].On["redesign"] = machine.Transitions{{Target: "plan"}}
	approval := m.States["plan"].States["approval"]
	approval.Meta.By = machine.Orchestrator
	m.States["plan"].States["approval"] = approval

	assert.Contains(t, m.Validate(anyRole),
		"pipeline: the loop design → approval → development → design has no limit; give one of its transitions a limit guard, or lead it through an owner step")
}

func TestStateNamesAreUniqueAcrossGroups(t *testing.T) {
	m := parse(t, groups)
	m.States["dev"].States["design"] = machine.State{Meta: machine.Meta{By: "owner"}, On: map[string]machine.Transitions{"GO": {{Target: "reviewed"}}}}

	assert.Contains(t, m.Validate(anyRole), "pipeline: two states are named design; a step's or a group's name is unique in the pipeline")
}

func TestMermaidDrawsAGroupAsABoxLeftThroughItsFinalStates(t *testing.T) {
	m := parse(t, groups)

	got := m.Mermaid("", nil)

	assert.Contains(t, got, "  subgraph s3 [\"dev\"]\n")
	assert.Contains(t, got, "\n  s1 ==>|\"approved\"| s3\n", "the top of the pipeline joins the boxes")
	assert.Contains(t, got, "\n  s1 <-.-|\"redesign ≤ 2, then dropped\"| s3\n")
	assert.Contains(t, got, "\n    e0([\"dropped\"])\n", "a way out to the end of the task gets its own end inside the box")
	assert.Contains(t, got, "\n    s5 -->|\"NEEDS_FIX > 3\"| e0\n")
	assert.NotContains(t, got, `"stuck"`)
}

func TestALoopThroughTheOwnerNeedsNoLimitAndTheOwnerTakesNone(t *testing.T) {
	m := parse(t, groups)
	m.States["dev"].On["redesign"] = machine.Transitions{{Target: "plan"}}
	assert.Empty(t, m.Validate(anyRole), "approval is the owner's: the owner decides how often the loop goes round")

	m.States["plan"].States["approval"].On["APPROVED"] = machine.Transitions{
		{Target: "approved", Guard: &machine.Guard{Type: "limit", Params: machine.Params{Max: 2}}}, {Target: "approved"}}
	assert.Contains(t, m.Validate(anyRole), "pipeline.states.plan.states.approval.on.APPROVED: the owner decides at approval, so its transitions take no limit")
}

func TestGroupsShareTheNamesOfTheirWaysOut(t *testing.T) {
	m := parse(t, groups)
	m.States["plan"].States["stuck"] = machine.State{Type: "final"}
	m.States["plan"].States["approval"].On["REJECTED"] = machine.Transitions{{Target: "stuck"}}
	m.States["plan"].On["stuck"] = machine.Transitions{{Target: "dropped"}}

	assert.Empty(t, m.Validate(anyRole))
	next, err := m.Next("approval", "REJECTED", nil)
	require.NoError(t, err)
	assert.Equal(t, "dropped", next)
}

func TestEmptyReportsAnOmittedNullOrEmptyPipeline(t *testing.T) {
	decode := func(t *testing.T, doc string) machine.Machine {
		t.Helper()
		var raw any
		require.NoError(t, yaml.Unmarshal([]byte(doc), &raw))
		var wrap struct {
			Pipeline machine.Machine `json:"pipeline"`
		}
		dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
			Result: &wrap, TagName: "json", ErrorUnused: true, DecodeHook: machine.TransitionForms,
		})
		require.NoError(t, err)
		require.NoError(t, dec.Decode(raw))
		return wrap.Pipeline
	}

	assert.True(t, (&machine.Machine{}).Empty())
	for name, doc := range map[string]string{
		"omitted": "{}",
		"null":    "pipeline: null",
		"empty":   "pipeline: {}",
	} {
		t.Run(name, func(t *testing.T) {
			m := decode(t, doc)
			assert.True(t, m.Empty())
		})
	}

	onlyInitial := decode(t, "pipeline: {initial: work}")
	assert.False(t, onlyInitial.Empty())
	assert.Equal(t, []string{"pipeline.states is empty"}, onlyInitial.Validate(anyRole))

	onlyStates := decode(t, "pipeline: {states: {done: {type: final}}}")
	assert.False(t, onlyStates.Empty())

	assert.False(t, parse(t, loops).Empty())
}

func problemsAbout(problems []string, words ...string) []string {
	var out []string
	for _, p := range problems {
		all := true
		for _, w := range words {
			all = all && strings.Contains(p, w)
		}
		if all {
			out = append(out, p)
		}
	}
	return out
}

func TestValidateRefusesReservedStepNamesBriefsAndTaskMd(t *testing.T) {
	for _, reserved := range []string{"briefs", "task.md"} {
		topLevel := parse(t, `
initial: `+reserved+`
states:
  `+reserved+`:
    meta: {roles: [architect]}
    on: {DONE: done}
  done: {type: final}
`)
		assert.NotEmpty(t, problemsAbout(topLevel.Validate(anyRole), reserved), "top-level %s", reserved)

		inGroup := parse(t, `
initial: plan
states:
  plan:
    initial: `+reserved+`
    states:
      `+reserved+`:
        meta: {roles: [architect]}
        on: {DONE: ok}
      ok: {type: final}
    on: {ok: done}
  done: {type: final}
`)
		assert.NotEmpty(t, problemsAbout(inGroup.Validate(anyRole), reserved), "in-group %s", reserved)
	}
}

func TestValidateRefusesAStepNameThatCannotBeAFolderName(t *testing.T) {
	for _, bad := range []string{"..", ".", "-h", "a/b", `a\b`, "a`b", `a"b`, "a\nb"} {
		topLevel := &machine.Machine{
			Initial: bad,
			States: map[string]machine.State{
				bad:    {Meta: machine.Meta{Roles: []string{"architect"}}, On: map[string]machine.Transitions{"DONE": {{Target: "done"}}}},
				"done": {Type: "final"},
			},
		}
		assert.NotEmpty(t, topLevel.Validate(anyRole), "top-level step %q", bad)

		inGroup := &machine.Machine{
			Initial: "plan",
			States: map[string]machine.State{
				"plan": {
					Initial: bad,
					States: map[string]machine.State{
						bad:  {Meta: machine.Meta{Roles: []string{"architect"}}, On: map[string]machine.Transitions{"DONE": {{Target: "ok"}}}},
						"ok": {Type: "final"},
					},
					On: map[string]machine.Transitions{"ok": {{Target: "done"}}},
				},
				"done": {Type: "final"},
			},
		}
		assert.NotEmpty(t, inGroup.Validate(anyRole), "grouped step %q", bad)
	}
}

func TestValidateRefusesARoleListedTwiceInAStep(t *testing.T) {
	topLevel := parse(t, `
initial: review
states:
  review:
    meta: {roles: [a, a]}
    on: {DONE: done}
  done: {type: final}
`)
	assert.Contains(t, topLevel.Validate(anyRole), "pipeline.states.review.meta.roles: a is listed twice")

	inGroup := parse(t, `
initial: verify
states:
  verify:
    initial: check
    states:
      check:
        meta: {roles: [a, b, a]}
        on: {PASS: ok}
      ok: {type: final}
    on: {ok: done}
  done: {type: final}
`)
	assert.Contains(t, inGroup.Validate(anyRole), "pipeline.states.verify.states.check.meta.roles: a is listed twice")
}
