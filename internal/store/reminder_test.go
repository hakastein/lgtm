package store_test

import (
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/store"
)

func TestAReminderIsDueEachTimeTheContextHasGrownByAStepOrWasCompacted(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	at := time.Now()
	for _, journal := range []string{"j1", "other"} {
		require.NoError(t, db.Event(store.Event{Time: at, Driver: "claude", Run: run, Name: "Stop", Session: journal, Journal: journal, Payload: []byte("{}")}))
	}
	var next int64
	request := func(journal string, usage agent.Usage) {
		t.Helper()
		next++
		at = at.Add(time.Minute)
		_, err := db.Read(store.Session{Journal: journal, Run: run, Next: next},
			&store.Batch{Next: next, Requests: []store.Request{{Time: at, Model: "m", Usage: usage}}})
		require.NoError(t, err)
	}
	due := func(journal string) bool {
		t.Helper()
		due, err := db.ClaimReminder(journal, 50)
		require.NoError(t, err)
		return due
	}

	assert.False(t, due("j1"), "no request is read yet")
	for _, turn := range []struct {
		name     string
		contexts []agent.Usage
		due      bool
	}{
		{"below a step", []agent.Usage{{InputTokens: 49}}, false},
		{"grown by a step, cached tokens included", []agent.Usage{{InputTokens: 20, CacheReadInputTokens: 20, CacheCreationInputTokens: 10}}, true},
		{"nothing new", nil, false},
		{"grown by less than a step since the reminder", []agent.Usage{{InputTokens: 99}}, false},
		{"grown by a step since the reminder", []agent.Usage{{InputTokens: 110}}, true},
		{"a little smaller", []agent.Usage{{InputTokens: 105}}, false},
		{"compacted within a turn to more than at the reminder", []agent.Usage{{InputTokens: 159}, {InputTokens: 115}}, true},
		{"compacted to less than at the reminder", []agent.Usage{{InputTokens: 30}}, true},
		{"grown by less than a step since the compaction", []agent.Usage{{InputTokens: 79}}, false},
	} {
		for _, usage := range turn.contexts {
			request("j1", usage)
		}
		request("other", agent.Usage{InputTokens: 10})

		assert.Equal(t, turn.due, due("j1"), turn.name)
		assert.False(t, due("other"), turn.name)
	}
}
