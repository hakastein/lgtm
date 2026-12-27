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

	assert.Empty(t, hook("Stop", role))
	assert.Empty(t, hook("Stop", orchestrator))
	var reminder string
	// The hook reads journals in the background.
	require.Eventually(t, func() bool {
		reminder = hook("UserPromptSubmit", orchestrator)
		return reminder != ""
	}, 10*time.Second, 50*time.Millisecond)

	var reply struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	require.NoError(t, json.Unmarshal([]byte(reminder), &reply))
	assert.Equal(t, "UserPromptSubmit", reply.HookSpecificOutput.HookEventName)
	assert.Contains(t, reply.HookSpecificOutput.AdditionalContext, filepath.Join(w.skills, "lgtm", "SKILL.md"))
	assert.Empty(t, hook("UserPromptSubmit", orchestrator), "the context has not grown since the reminder")
	assert.Empty(t, hook("UserPromptSubmit", role), "the session of a role")
}
