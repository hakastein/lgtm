package usage_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hakastein/smith/drivers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

func TestModelSupportsJudgesEachHarnessModelAndEffortOnce(t *testing.T) {
	type checks = map[settings.Model]drivers.ModelCheck
	type verdict struct {
		level   pipeline.Level
		support usage.ModelSupport
	}
	opusHigh := settings.Model{Name: "opus", Effort: "high"}
	opusXhigh := settings.Model{Name: "opus", Effort: "xhigh"}
	sonnetHigh := settings.Model{Name: "sonnet", Effort: "high"}
	noXhigh := drivers.ModelCheck{Refused: drivers.RefusedEffort, Offered: []string{"low", "high"}}
	noOpus := drivers.ModelCheck{Refused: drivers.RefusedModel, Offered: []string{"neon"}}

	for name, tc := range map[string]struct {
		performers []pipeline.Performer
		answers    map[string]usage.ModelAnswer
		want       []verdict
	}{
		"performers with one model at one effort share a verdict": {
			performers: []pipeline.Performer{{At: "task.qa.qa", Harness: "claude", Model: opusHigh}, {At: "task.build.developer", Harness: "claude", Model: opusHigh}},
			answers:    map[string]usage.ModelAnswer{"claude": {Checks: checks{opusHigh: {}}}},
			want: []verdict{
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"task.qa.qa", "task.build.developer"}}},
			},
		},
		"two efforts of a model are judged apart": {
			performers: []pipeline.Performer{{At: "a", Harness: "claude", Model: opusXhigh}, {At: "b", Harness: "claude", Model: opusHigh}},
			answers:    map[string]usage.ModelAnswer{"claude": {Checks: checks{opusHigh: {}, opusXhigh: noXhigh}}},
			want: []verdict{
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"b"}}},
				{pipeline.Fail, usage.ModelSupport{Harness: "claude", Model: opusXhigh, Places: []string{"a"}, Check: noXhigh}},
			},
		},
		"a model on two harnesses has the answer of each": {
			performers: []pipeline.Performer{{At: "a", Harness: "claude", Model: opusHigh}, {At: "b", Harness: "antigravity", Model: opusHigh}},
			answers:    map[string]usage.ModelAnswer{"claude": {Checks: checks{opusHigh: {}}}, "antigravity": {Checks: checks{opusHigh: noOpus}}},
			want: []verdict{
				{pipeline.Fail, usage.ModelSupport{Harness: "antigravity", Model: opusHigh, Places: []string{"b"}, Check: noOpus}},
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"a"}}},
			},
		},
		"a harness that did not answer fails once, whatever it was asked": {
			performers: []pipeline.Performer{{At: "a", Harness: "codex", Model: opusHigh}, {At: "b", Harness: "codex", Model: sonnetHigh}, {At: "c", Harness: "claude", Model: opusHigh}},
			answers:    map[string]usage.ModelAnswer{"codex": {Err: errors.New("signed out")}, "claude": {Checks: checks{opusHigh: {}}}},
			want: []verdict{
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"c"}}},
				{pipeline.Fail, usage.ModelSupport{Harness: "codex", Unread: "signed out"}},
			},
		},
		"models of an unknown harness are not checked": {
			performers: []pipeline.Performer{{At: "a", Model: sonnetHigh}, {At: "b", Model: opusXhigh}, {At: "c", Model: sonnetHigh}},
			want: []verdict{
				{pipeline.Skip, usage.ModelSupport{Model: opusXhigh, Places: []string{"b"}}},
				{pipeline.Skip, usage.ModelSupport{Model: sonnetHigh, Places: []string{"a", "c"}}},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var got []verdict
			for _, s := range usage.ModelSupports(tc.performers, tc.answers) {
				got = append(got, verdict{s.Level(), s})
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAModelWithoutAnAnswerIsNotAccepted(t *testing.T) {
	asked := settings.Model{Name: "opus", Effort: "high"}
	for name, answers := range map[string]map[string]usage.ModelAnswer{
		"no answer of the harness":                    {},
		"an answer about another effort of the model": {"claude": {Checks: map[settings.Model]drivers.ModelCheck{{Name: "opus", Effort: "low"}: {}}}},
	} {
		t.Run(name, func(t *testing.T) {
			got := usage.ModelSupports([]pipeline.Performer{{At: "a", Harness: "claude", Model: asked}}, answers)

			require.Len(t, got, 1)
			assert.Equal(t, pipeline.Fail, got[0].Level())
			assert.NotEmpty(t, got[0].Unread)
			assert.Equal(t, usage.ModelSupport{Harness: "claude", Unread: got[0].Unread}, got[0])
		})
	}
}

func TestAReasonOfSeveralLinesIsKeptOnOne(t *testing.T) {
	signedOut := errors.New("exit status 1: Fetching available models...\r\nError: Please sign in\nto continue")
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, db.SaveSubscription("antigravity", time.Now(), nil, signedOut))

	readings, err := usage.Readings(db.Reader, &settings.Settings{Limits: map[string]map[string]float64{"antigravity": {"five_hour": 90}}})
	require.NoError(t, err)
	require.Len(t, readings, 1)
	supports := usage.ModelSupports(
		[]pipeline.Performer{{At: "a", Harness: "antigravity", Model: settings.Model{Name: "neon"}}},
		map[string]usage.ModelAnswer{"antigravity": {Err: signedOut}},
	)
	require.Len(t, supports, 1)

	for _, unread := range []string{readings[0].Unread, supports[0].Unread} {
		assert.NotContains(t, unread, "\n")
		assert.NotContains(t, unread, "\r")
		assert.Contains(t, unread, "Please sign in")
	}
}
