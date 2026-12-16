package machine_test

import (
	"encoding/json"
	"strings"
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

	edges, ok := m.Edges(machine.Move{From: "development", Event: "DESIGN_DOES_NOT_FIT", To: "design"})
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

func inputsPipeline(inputs string) string {
	return `
initial: design
states:
  design:
    meta: {roles: [architect]}
    on: {DONE: prepare}
  prepare:
    meta: {by: orchestrator}
    on: {DONE: review}
  review:
    meta: {roles: [reviewer], ` + inputs + `}
    on: {PASS: approval, FAIL: approval}
  approval:
    meta: {by: owner}
    on: {APPROVED: done, CHANGES_REQUESTED: design}
  done: {type: final}
`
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

func TestMetaInputsNameTheStepsWhoseAnswersAStepReadsIncludingItselfAndOtherGroups(t *testing.T) {
	m := parse(t, inputsPipeline("inputs: [design, review]"))

	assert.Equal(t, []string{"design", "review"}, m.States["review"].Meta.Inputs)
	assert.Empty(t, m.Validate(anyRole), "a step may name itself: a review reads the findings of the rounds before")

	grouped := parse(t, `
initial: plan
states:
  plan:
    initial: design
    states:
      design:
        meta: {roles: [architect], inputs: [design]}
        on: {DONE: approved}
      approved: {type: final}
    on: {approved: build}
  build:
    initial: write
    states:
      write:
        meta: {roles: [developer], inputs: [design, write, check]}
        on: {DONE: check}
      check:
        meta: {roles: [reviewer], inputs: [design, write, check]}
        on: {PASS: done, FAIL: [{target: write, guard: {type: limit, params: {max: 2}}}, done]}
      done: {type: final}
    on: {done: finished}
  finished: {type: final}
`)
	assert.Empty(t, grouped.Validate(anyRole), "a step in one group may read answers of steps in other groups")
}

func TestAWorkflowWithoutInputsIsValid(t *testing.T) {
	m := parse(t, inputsPipeline("file: review.md"))

	assert.Empty(t, m.States["review"].Meta.Inputs)
	assert.Empty(t, m.Validate(anyRole))
}

func TestValidateRefusesAnInputThatIsNotAStepWithRoles(t *testing.T) {
	m := parse(t, inputsPipeline("inputs: [design, nope, prepare, approval, done]"))

	assert.ElementsMatch(t, []string{
		"pipeline.states.review.meta.inputs: nope is not a step with roles",
		"pipeline.states.review.meta.inputs: prepare is not a step with roles",
		"pipeline.states.review.meta.inputs: approval is not a step with roles",
		"pipeline.states.review.meta.inputs: done is not a step with roles",
	}, m.Validate(anyRole))
}

func TestValidateRefusesAGroupOrGroupExitAsAnInputAndInputsOnAGroup(t *testing.T) {
	m := parse(t, `
initial: build
states:
  build:
    initial: write
    meta: {inputs: [write]}
    states:
      write:
        meta: {roles: [developer]}
        on: {DONE: built}
      built: {type: final}
    on: {built: verify}
  verify:
    initial: check
    states:
      check:
        meta: {roles: [reviewer], inputs: [build, built, nope]}
        on: {PASS: ok}
      ok: {type: final}
    on: {ok: done}
  done: {type: final}
`)

	problems := m.Validate(anyRole)

	assert.Contains(t, problems, "pipeline.states.verify.states.check.meta.inputs: build is not a step with roles")
	assert.Contains(t, problems, "pipeline.states.verify.states.check.meta.inputs: built is not a step with roles")
	assert.Contains(t, problems, "pipeline.states.verify.states.check.meta.inputs: nope is not a step with roles")
	assert.NotEmpty(t, problemsAbout(problems, "pipeline.states.build", "inputs"), "a group has no inputs; its steps have them")
}

func TestValidateAcceptsInputsOnOwnerAndOrchestratorStepsAndRefusesThemOnAFinalState(t *testing.T) {
	valid := parse(t, `
initial: design
states:
  design:
    meta: {roles: [architect]}
    on: {DONE: prepare}
  prepare:
    meta: {by: orchestrator, inputs: [design]}
    on: {DONE: approval}
  approval:
    meta: {by: owner, inputs: [design]}
    on: {APPROVED: done}
  done: {type: final}
`)
	assert.Empty(t, valid.Validate(anyRole))

	invalid := parse(t, `
initial: design
states:
  design:
    meta: {roles: [architect]}
    on: {DONE: prepare}
  prepare:
    meta: {by: orchestrator, inputs: [approval]}
    on: {DONE: approval}
  approval:
    meta: {by: owner, inputs: [nope]}
    on: {APPROVED: done}
  done:
    type: final
    meta: {inputs: [design]}
`)

	problems := invalid.Validate(anyRole)

	assert.Contains(t, problems, "pipeline.states.prepare.meta.inputs: approval is not a step with roles")
	assert.Contains(t, problems, "pipeline.states.approval.meta.inputs: nope is not a step with roles")
	assert.NotEmpty(t, problemsAbout(problems, "pipeline.states.done"))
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
