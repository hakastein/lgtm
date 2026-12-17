package settings_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

func TestLoadAcceptsPersistentOnStepsWithAgentAndCommandRoles(t *testing.T) {
	t.Run("agent and command roles in one settings file", func(t *testing.T) {
		configDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), `
models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  architect: {file: architect.md}
  runner: {command: "codex exec {brief}"}
pipeline:
  initial: design
  states:
    design:
      meta: {roles: [architect, runner], persistent: task}
      on: {DONE: build}
    build:
      initial: work
      states:
        work:
          meta: {roles: [runner], persistent: group}
          on: {DONE: ok}
        ok: {type: final}
      on: {ok: done}
    done: {type: final}
`)

		s, err := settings.Load(configDir, repo)

		require.NoError(t, err)
		assert.Equal(t, "codex exec {brief}", s.Roles["runner"].Command)
	})

	t.Run("local override switches a persistent step role to a command role", func(t *testing.T) {
		configDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), `
models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  architect: {file: architect.md}
pipeline:
  initial: design
  states:
    design:
      meta: {roles: [architect], persistent: task}
      on: {DONE: done}
    done: {type: final}
`)
		write(t, filepath.Join(repo, settings.LocalFileName), `
roles:
  architect: {command: "codex exec {brief}"}
`)

		s, err := settings.Load(configDir, repo)

		require.NoError(t, err)
		assert.Equal(t, "codex exec {brief}", s.Roles["architect"].Command)
		assert.Empty(t, s.Roles["architect"].Models)
	})
}

func TestLoadRefusesEveryInvalidPersistentWithItsStatePath(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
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
          on: {DONE: prep}
        prep:
          meta: {by: orchestrator, persistent: group}
          on: {DONE: nested_grp}
        nested_grp:
          initial: inner
          meta: {roles: [maker], persistent: group}
          states:
            inner:
              meta: {roles: [maker], persistent: group}
              on: {DONE: inner_out}
            inner_out: {type: final, meta: {persistent: group}}
          on: {inner_out: out}
        out: {type: final, meta: {roles: [maker], persistent: task}}
      on: {out: end}
    end: {type: final, meta: {persistent: task}}
    end_with_roles: {type: final, meta: {roles: [maker], persistent: task}}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "has invalid keys")
	lines := strings.Split(err.Error(), "\n")
	for _, statePath := range []string{
		"pipeline.states.top",
		"pipeline.states.grp",
		"pipeline.states.grp.states.badval",
		"pipeline.states.grp.states.ask",
		"pipeline.states.grp.states.prep",
		"pipeline.states.grp.states.nested_grp",
		"pipeline.states.grp.states.nested_grp.states.inner_out",
		"pipeline.states.grp.states.out",
		"pipeline.states.end",
		"pipeline.states.end_with_roles",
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
		assert.True(t, found, "expected persistent refusal at %s in:\n%s", statePath, err.Error())
	}
	assert.NotContains(t, err.Error(), "pipeline.states.grp.states.nested_grp.states.inner.meta")
}
