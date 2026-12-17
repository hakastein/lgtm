package main_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func parseTaskReport(t *testing.T, out string) (map[string]any, []map[string]any) {
	t.Helper()
	var raw map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &raw), out)
	var launches []map[string]any
	if items, ok := raw["launches"].([]any); ok {
		for _, item := range items {
			m, ok := item.(map[string]any)
			require.True(t, ok, "launch entry is not a map: %#v", item)
			launches = append(launches, m)
		}
	}
	return raw, launches
}

func findLaunch(t *testing.T, launches []map[string]any, role, model string) map[string]any {
	t.Helper()
	for _, l := range launches {
		gotRole, _ := l["role"].(string)
		gotModel, _ := l["model"].(string)
		if gotRole == role && (model == "" || gotModel == model) {
			return l
		}
	}
	t.Fatalf("launch for role %q model %q not found in %#v", role, model, launches)
	return nil
}

func writeBrief(t *testing.T, launch map[string]any) string {
	t.Helper()
	path, ok := launch["brief"].(string)
	require.True(t, ok && path != "", "launch has no brief path: %#v", launch)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("brief\n"), 0o644))
	return path
}

func TestTaskLaunchesCarryPersistentAndContinuesForSeatedRolesOnly(t *testing.T) {
	dir, run := workspace(t, `roles:
  architect: {assignment: design, helpers: [scribe]}
  scribe: {assignment: notes}
  lead: {assignment: review}
  developer: {assignment: build}
pipeline:
  initial: plan
  states:
    plan:
      initial: design
      states:
        design:
          meta: {roles: [architect], persistent: task}
          on: {DONE: design-review}
        design-review:
          meta: {roles: [lead]}
          on:
            PASS: planned
            CHANGES_REQUESTED:
              - {target: design, guard: {type: limit, params: {max: 5}}}
              - planned
        planned: {type: final}
      on: {planned: build}
    build:
      initial: work
      states:
        work:
          meta: {roles: [developer]}
          on: {DONE: triage}
        triage:
          meta: {roles: [architect], persistent: task}
          on:
            PASS: ok
            REDESIGN: redesign
        redesign: {type: final}
        ok: {type: final}
      on:
        redesign:
          - {target: plan, guard: {type: limit, params: {max: 5}}}
          - done
        ok: done
    done: {type: final}
`)
	out, err := run(dir, "run", "start")
	require.NoError(t, err, out)

	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	report, launches := parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent", "taskReport does not carry persistent")
	arch1 := findLaunch(t, launches, "architect", "")
	scribe1 := findLaunch(t, launches, "scribe", "")
	assert.Equal(t, "task", arch1["persistent"])
	assert.NotContains(t, arch1, "continues")
	assert.NotContains(t, scribe1, "persistent")
	assert.NotContains(t, scribe1, "continues")

	out, err = run(dir, "task", "show", "T-1")
	require.NoError(t, err, out)
	showReport, showLaunches := parseTaskReport(t, out)
	assert.NotContains(t, showReport, "persistent")
	assert.Equal(t, "task", findLaunch(t, showLaunches, "architect", "")["persistent"])
	assert.NotContains(t, findLaunch(t, showLaunches, "scribe", ""), "persistent")

	designBrief1 := writeBrief(t, arch1)
	writeBrief(t, scribe1)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	report, launches = parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	lead := findLaunch(t, launches, "lead", "")
	assert.NotContains(t, lead, "persistent")
	assert.NotContains(t, lead, "continues")

	out, err = run(dir, "task", "advance", "T-1", "CHANGES_REQUESTED")
	require.NoError(t, err, out)
	report, launches = parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	arch2 := findLaunch(t, launches, "architect", "")
	scribe2 := findLaunch(t, launches, "scribe", "")
	assert.Equal(t, "task", arch2["persistent"])
	assert.Equal(t, designBrief1, arch2["continues"])
	assert.NotContains(t, scribe2, "persistent")
	assert.NotContains(t, scribe2, "continues")

	out, err = run(dir, "task", "show", "T-1")
	require.NoError(t, err, out)
	_, showLaunches = parseTaskReport(t, out)
	assert.Equal(t, designBrief1, findLaunch(t, showLaunches, "architect", "")["continues"])
	assert.NotContains(t, findLaunch(t, showLaunches, "scribe", ""), "continues")

	designBrief2 := writeBrief(t, arch2)
	writeBrief(t, scribe2)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "PASS")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	dev := findLaunch(t, launches, "developer", "")
	assert.NotContains(t, dev, "persistent")
	assert.NotContains(t, dev, "continues")

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	report, launches = parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	triageArch := findLaunch(t, launches, "architect", "")
	triageScribe := findLaunch(t, launches, "scribe", "")
	assert.Equal(t, "task", triageArch["persistent"])
	assert.Equal(t, designBrief2, triageArch["continues"])
	assert.NotContains(t, triageScribe, "persistent")
	assert.NotContains(t, triageScribe, "continues")

	triageBrief := writeBrief(t, triageArch)

	out, err = run(dir, "task", "advance", "T-1", "REDESIGN")
	require.NoError(t, err, out)
	report, launches = parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	arch3 := findLaunch(t, launches, "architect", "")
	assert.Equal(t, "task", arch3["persistent"])
	assert.Equal(t, triageBrief, arch3["continues"])
}

func TestGroupPersistenceContinuesWithinGroupAndResetsOnExitOrSelfTransition(t *testing.T) {
	dir, run := workspace(t, `roles:
  developer: {assignment: code, helpers: [writer]}
  writer: {assignment: docs}
  reviewer: {assignment: review}
  qa: {assignment: verify}
pipeline:
  initial: build
  states:
    build:
      initial: dev
      states:
        dev:
          meta: {roles: [developer], persistent: group}
          on: {DONE: review, AGAIN: again}
        review:
          meta: {roles: [reviewer]}
          on:
            PASS: built
            FIX:
              - {target: dev, guard: {type: limit, params: {max: 5}}}
              - gate
            ESCALATE: gate
        gate:
          meta: {by: owner}
          on: {NEEDS_FIX: dev, PASS: built}
        again: {type: final}
        built: {type: final}
      on:
        again:
          - {target: build, guard: {type: limit, params: {max: 5}}}
          - done
        built: verify
    verify:
      initial: qa
      states:
        qa:
          meta: {roles: [qa]}
          on:
            PASS: ok
            FAIL:
              - {target: failed, guard: {type: limit, params: {max: 5}}}
              - ok
        ok: {type: final}
        failed: {type: final}
      on: {ok: done, failed: build}
    done: {type: final}
`)
	out, err := run(dir, "run", "start")
	require.NoError(t, err, out)

	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	report, launches := parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	dev1 := findLaunch(t, launches, "developer", "")
	writer1 := findLaunch(t, launches, "writer", "")
	assert.Equal(t, "group", dev1["persistent"])
	assert.NotContains(t, dev1, "continues")
	assert.NotContains(t, writer1, "persistent")
	assert.NotContains(t, writer1, "continues")
	brief1 := writeBrief(t, dev1)
	writeBrief(t, writer1)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "FIX")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	dev2 := findLaunch(t, launches, "developer", "")
	writer2 := findLaunch(t, launches, "writer", "")
	assert.Equal(t, "group", dev2["persistent"])
	assert.Equal(t, brief1, dev2["continues"])
	assert.NotContains(t, writer2, "persistent")
	assert.NotContains(t, writer2, "continues")
	brief2 := writeBrief(t, dev2)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "ESCALATE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "NEEDS_FIX")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	dev3 := findLaunch(t, launches, "developer", "")
	assert.Equal(t, "group", dev3["persistent"])
	assert.Equal(t, brief2, dev3["continues"])
	writeBrief(t, dev3)

	// Group self-transition resets group persistence.
	out, err = run(dir, "task", "advance", "T-1", "AGAIN")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	dev4 := findLaunch(t, launches, "developer", "")
	assert.Equal(t, "group", dev4["persistent"])
	assert.NotContains(t, dev4, "continues")
	brief4 := writeBrief(t, dev4)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "FIX")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	dev5 := findLaunch(t, launches, "developer", "")
	assert.Equal(t, brief4, dev5["continues"])
	writeBrief(t, dev5)

	// Leaving the group to verify and returning resets group persistence.
	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "PASS")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "FAIL")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	dev6 := findLaunch(t, launches, "developer", "")
	assert.Equal(t, "group", dev6["persistent"])
	assert.NotContains(t, dev6, "continues")
}

func TestContinuesSkipsEarlierVisitsWithoutABriefOnDisk(t *testing.T) {
	dir, run := workspace(t, `roles:
  architect: {assignment: design}
  lead: {assignment: review}
pipeline:
  initial: design
  states:
    design:
      meta: {roles: [architect], persistent: task}
      on: {DONE: review}
    review:
      meta: {roles: [lead]}
      on:
        PASS: done
        CHANGES:
          - {target: design, guard: {type: limit, params: {max: 5}}}
          - done
    done: {type: final}
`)
	out, err := run(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)

	// Round 1 brief is never written.
	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches := parseTaskReport(t, out)
	r2 := findLaunch(t, launches, "architect", "")
	assert.Equal(t, "task", r2["persistent"])
	assert.NotContains(t, r2, "continues")

	// Round 2 gets a brief; round 3 does not.
	brief2 := writeBrief(t, r2)
	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	assert.Equal(t, brief2, findLaunch(t, launches, "architect", "")["continues"])

	// Advance past round 3 without writing its brief; round 4 must continue round 2.
	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	assert.Equal(t, brief2, findLaunch(t, launches, "architect", "")["continues"])

	out, err = run(dir, "task", "show", "T-1")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	assert.Equal(t, brief2, findLaunch(t, launches, "architect", "")["continues"])
}

func TestContinuesMatchesPerModelForMultiModelRoles(t *testing.T) {
	dir, run := workspace(t, `roles:
  architect: {assignment: design, models: [alpha, beta]}
  lead: {assignment: review}
pipeline:
  initial: design
  states:
    design:
      meta: {roles: [architect], persistent: task}
      on: {DONE: review}
    review:
      meta: {roles: [lead]}
      on:
        PASS: done
        CHANGES:
          - {target: design, guard: {type: limit, params: {max: 5}}}
          - done
    done: {type: final}
`)
	out, err := run(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	_, launches := parseTaskReport(t, out)
	alpha1 := findLaunch(t, launches, "architect", "alpha")
	beta1 := findLaunch(t, launches, "architect", "beta")
	assert.Equal(t, "task", alpha1["persistent"])
	assert.Equal(t, "task", beta1["persistent"])
	assert.NotContains(t, alpha1, "continues")
	assert.NotContains(t, beta1, "continues")

	// Write only alpha on round 1.
	alphaBrief1 := writeBrief(t, alpha1)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	alpha2 := findLaunch(t, launches, "architect", "alpha")
	beta2 := findLaunch(t, launches, "architect", "beta")
	assert.Equal(t, alphaBrief1, alpha2["continues"])
	assert.NotContains(t, beta2, "continues", "beta must not continue alpha's brief")

	// Write both alpha and beta on round 2.
	alphaBrief2 := writeBrief(t, alpha2)
	betaBrief2 := writeBrief(t, beta2)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	alpha3 := findLaunch(t, launches, "architect", "alpha")
	beta3 := findLaunch(t, launches, "architect", "beta")
	assert.Equal(t, alphaBrief2, alpha3["continues"])
	assert.Equal(t, betaBrief2, beta3["continues"])

	// Write only alpha on round 3; on round 4 alpha continues round 3 and beta continues round 2.
	alphaBrief3 := writeBrief(t, alpha3)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	assert.Equal(t, alphaBrief3, findLaunch(t, launches, "architect", "alpha")["continues"])
	assert.Equal(t, betaBrief2, findLaunch(t, launches, "architect", "beta")["continues"])
}

func TestCommandRoleAtPersistentStepLoadsAndContinues(t *testing.T) {
	dir, run := workspace(t, `roles:
  architect: {assignment: design}
  lead: {assignment: review}
pipeline:
  initial: design
  states:
    design:
      meta: {roles: [architect], persistent: task}
      on: {DONE: review}
    review:
      meta: {roles: [lead]}
      on:
        PASS: done
        CHANGES:
          - {target: design, guard: {type: limit, params: {max: 5}}}
          - done
    done: {type: final}
`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.local.yaml"), []byte("roles:\n  architect: {command: \"echo {brief}\"}\n"), 0o644))

	out, err := run(dir, "config")
	require.NoError(t, err, out)

	out, err = run(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	report, launches := parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	r1 := findLaunch(t, launches, "architect", "")
	assert.Equal(t, "task", r1["persistent"])
	assert.NotContains(t, r1, "continues")
	brief1 := writeBrief(t, r1)

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "CHANGES")
	require.NoError(t, err, out)
	_, launches = parseTaskReport(t, out)
	r2 := findLaunch(t, launches, "architect", "")
	assert.Equal(t, "task", r2["persistent"])
	assert.Equal(t, brief1, r2["continues"])
}

func TestWorkflowWithoutPersistentPrintsNoPersistentOrContinues(t *testing.T) {
	dir, run := workspace(t, `roles:
  worker: {assignment: work, helpers: [scribe]}
  scribe: {assignment: notes}
  checker: {assignment: check}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: check}
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: work, guard: {type: limit, params: {max: 3}}}
          - done
    done: {type: final}
`)
	out, err := run(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	report, launches := parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	for _, l := range launches {
		assert.NotContains(t, l, "persistent")
		assert.NotContains(t, l, "continues")
		writeBrief(t, l)
	}

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "advance", "T-1", "FAIL")
	require.NoError(t, err, out)
	report, launches = parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	for _, l := range launches {
		assert.NotContains(t, l, "persistent")
		assert.NotContains(t, l, "continues")
	}

	out, err = run(dir, "task", "show", "T-1")
	require.NoError(t, err, out)
	report, launches = parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	for _, l := range launches {
		assert.NotContains(t, l, "persistent")
		assert.NotContains(t, l, "continues")
	}
}

func TestExistingTaskTakesPersistentAfterItIsAddedToTheWorkflow(t *testing.T) {
	baseWorkflow := `roles:
  architect: {assignment: design}
pipeline:
  initial: design
  states:
    design:
      meta: {roles: [architect]}
      on: {DONE: triage}
    triage:
      meta: {roles: [architect]}
      on: {PASS: done}
    done: {type: final}
`
	dir, run := workspace(t, baseWorkflow)
	out, err := run(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = run(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	_, launches := parseTaskReport(t, out)
	designBrief := writeBrief(t, findLaunch(t, launches, "architect", ""))

	out, err = run(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)

	// Enable persistent: task on the existing run's workflow without touching the database.
	settingsPath := filepath.Join(dir, "lgtm.yaml")
	raw, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	updated := strings.ReplaceAll(string(raw), "meta: {roles: [architect]}", "meta: {roles: [architect], persistent: task}")
	require.NoError(t, os.WriteFile(settingsPath, []byte(updated), 0o644))

	out, err = run(dir, "task", "show", "T-1")
	require.NoError(t, err, out)
	report, launches := parseTaskReport(t, out)
	assert.NotContains(t, report, "persistent")
	triageArch := findLaunch(t, launches, "architect", "")
	assert.Equal(t, "task", triageArch["persistent"])
	assert.Equal(t, designBrief, triageArch["continues"])
}

func TestConfigReportsEveryPersistentRefusalWithItsStatePath(t *testing.T) {
	dir, run := workspace(t, `roles:
  maker: {assignment: make}
pipeline:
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
          on: {DONE: ask}
        ask:
          meta: {by: owner, persistent: task}
          on: {DONE: nested}
        nested:
          initial: inner
          meta: {roles: [maker], persistent: group}
          states:
            inner:
              meta: {roles: [maker], persistent: group}
              on: {DONE: out}
            out: {type: final, meta: {persistent: group}}
          on: {out: done_grp}
        done_grp: {type: final, meta: {roles: [maker], persistent: task}}
      on: {done_grp: end}
    end: {type: final, meta: {persistent: task}}
    end_roles: {type: final, meta: {roles: [maker], persistent: task}}
`)

	out, err := run(dir, "config")
	require.Error(t, err)
	assert.NotContains(t, out, "has invalid keys")
	lines := strings.Split(out, "\n")
	for _, statePath := range []string{
		"pipeline.states.top",
		"pipeline.states.grp",
		"pipeline.states.grp.states.badval",
		"pipeline.states.grp.states.ask",
		"pipeline.states.grp.states.nested",
		"pipeline.states.grp.states.nested.states.out",
		"pipeline.states.grp.states.done_grp",
		"pipeline.states.end",
		"pipeline.states.end_roles",
	} {
		found := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.Contains(trimmed, "persistent") &&
				(strings.HasPrefix(trimmed, statePath+".meta") || strings.HasPrefix(trimmed, statePath+" ") || strings.HasPrefix(trimmed, statePath+":")) {
				found = true
				break
			}
		}
		assert.True(t, found, "expected persistent refusal at %s in:\n%s", statePath, out)
	}
	assert.NotContains(t, out, "pipeline.states.grp.states.nested.states.inner.meta")
}
