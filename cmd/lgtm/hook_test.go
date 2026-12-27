package main_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/store"
)

func TestHookRemindsTheOrchestratorOfItsRoleOnceItsContextHasGrown(t *testing.T) {
	w := workspace(t, "", "")
	out, err := w.runAs("claude", w.repo, "run", "start")
	require.NoError(t, err, out)
	hook := func(event, session string) string {
		t.Helper()
		journal := filepath.Join(w.home, session+".jsonl")
		if _, err := os.Stat(journal); err != nil {
			require.NoError(t, os.WriteFile(journal, fmt.Appendf(nil, `{"type":"assistant","sessionId":%q,"timestamp":"2026-01-01T10:00:00Z",`+
				`"message":{"id":"msg-1","model":"m","content":[],"usage":{"input_tokens":60000,"output_tokens":1}}}`+"\n", session), 0o644))
		}
		payload, err := json.Marshal(map[string]string{"hook_event_name": event, "session_id": session, "transcript_path": journal, "cwd": w.repo})
		require.NoError(t, err)
		cmd := w.cmd(w.repo, "hook", "claude")
		cmd.Stdin = strings.NewReader(string(payload))
		stdout, err := cmd.Output()
		require.NoError(t, err)
		return string(stdout)
	}
	const orchestrator, role = "lgtm-test-session", "role-session"

	// Time for the background processes of the last hook to finish before the data directory is removed.
	t.Cleanup(func() { time.Sleep(300 * time.Millisecond) })
	hook("Stop", role)
	hook("Stop", orchestrator)
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.Run(w.repo)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		requests, err := db.Requests(run)
		return err == nil && len(requests) == 2
	}, 10*time.Second, 50*time.Millisecond, "the hook reads the journals in the background")

	assert.Empty(t, hook("Stop", orchestrator))
	assert.Empty(t, hook("UserPromptSubmit", role))
	reminder := hook("UserPromptSubmit", orchestrator)
	assert.Empty(t, hook("UserPromptSubmit", orchestrator), "the context has not grown since the reminder")

	var reply struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	require.NoError(t, json.Unmarshal([]byte(reminder), &reply))
	assert.Equal(t, "UserPromptSubmit", reply.HookSpecificOutput.HookEventName)
	assert.Contains(t, reply.HookSpecificOutput.AdditionalContext, "You are the LGTM orchestrator")
	assert.Contains(t, reply.HookSpecificOutput.AdditionalContext, filepath.Join(w.skills, "lgtm", "SKILL.md"))
}
