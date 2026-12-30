package usage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hakastein/smith/drivers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/usage"
)

func TestEachHarnessIsAskedOnceAboutEveryModelAtAnEffort(t *testing.T) {
	opusHigh := settings.Model{Name: "opus", Effort: "high"}
	opusXhigh := settings.Model{Name: "opus", Effort: "xhigh"}

	assert.Equal(t, map[string][]drivers.Model{
		"claude": {{Name: "opus", Effort: "xhigh"}, {Name: "opus", Effort: "high"}},
		"codex":  {{Name: "opus", Effort: "high"}},
	}, usage.ModelsByHarness([]pipeline.Performer{
		{At: "a", Harness: "claude", Model: opusXhigh},
		{At: "b", Harness: "claude", Model: opusHigh},
		{At: "c", Harness: "codex", Model: opusHigh},
		{At: "d", Harness: "claude", Model: opusXhigh},
		{At: "e", Model: settings.Model{Name: "neon"}},
	}))
}

func TestAHarnessWhoseProgramIsNotFoundAnswersWithTheReason(t *testing.T) {
	notFound := errors.New("no codex here")

	answers := usage.CheckModels(context.Background(),
		map[string]usage.Program{"codex": {Err: notFound}},
		map[string][]drivers.Model{"codex": {{Name: "opus", Effort: "high"}}})

	require.Contains(t, answers, "codex")
	assert.ErrorIs(t, answers["codex"].Err, notFound)
}

func TestModelSupportsJudgesEachHarnessModelAndEffortOnce(t *testing.T) {
	type verdict struct {
		level   pipeline.Level
		support usage.ModelSupport
	}
	opusHigh := settings.Model{Name: "opus", Effort: "high"}
	opusXhigh := settings.Model{Name: "opus", Effort: "xhigh"}
	sonnetHigh := settings.Model{Name: "sonnet", Effort: "high"}
	accepted := drivers.ModelCheck{}
	noXhigh := drivers.ModelCheck{Refused: drivers.RefusedEffort, Offered: []string{"low", "high"}}
	noOpus := drivers.ModelCheck{Refused: drivers.RefusedModel, Offered: []string{"neon"}}
	answer := func(m settings.Model, c drivers.ModelCheck) usage.ModelAnswer {
		return usage.ModelAnswer{Models: []drivers.Model{drivers.Model(m)}, Checks: []drivers.ModelCheck{c}}
	}

	for name, tc := range map[string]struct {
		performers []pipeline.Performer
		answers    map[string]usage.ModelAnswer
		want       []verdict
	}{
		"performers with one model at one effort share a verdict": {
			performers: []pipeline.Performer{{At: "task.qa.qa", Harness: "claude", Model: opusHigh}, {At: "task.build.developer", Harness: "claude", Model: opusHigh}},
			answers:    map[string]usage.ModelAnswer{"claude": answer(opusHigh, accepted)},
			want: []verdict{
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"task.qa.qa", "task.build.developer"}}},
			},
		},
		"two efforts of a model are judged apart": {
			performers: []pipeline.Performer{{At: "a", Harness: "claude", Model: opusXhigh}, {At: "b", Harness: "claude", Model: opusHigh}},
			answers: map[string]usage.ModelAnswer{"claude": {
				Models: []drivers.Model{drivers.Model(opusHigh), drivers.Model(opusXhigh)},
				Checks: []drivers.ModelCheck{accepted, noXhigh},
			}},
			want: []verdict{
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"b"}}},
				{pipeline.Fail, usage.ModelSupport{Harness: "claude", Model: opusXhigh, Places: []string{"a"}, Check: noXhigh}},
			},
		},
		"a model on two harnesses has the answer of each": {
			performers: []pipeline.Performer{{At: "a", Harness: "claude", Model: opusHigh}, {At: "b", Harness: "antigravity", Model: opusHigh}},
			answers:    map[string]usage.ModelAnswer{"claude": answer(opusHigh, accepted), "antigravity": answer(opusHigh, noOpus)},
			want: []verdict{
				{pipeline.Fail, usage.ModelSupport{Harness: "antigravity", Model: opusHigh, Places: []string{"b"}, Check: noOpus}},
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"a"}}},
			},
		},
		"a harness that did not answer fails once, with its reason on one line": {
			performers: []pipeline.Performer{{At: "a", Harness: "codex", Model: opusHigh}, {At: "b", Harness: "codex", Model: sonnetHigh}, {At: "c", Harness: "claude", Model: opusHigh}},
			answers: map[string]usage.ModelAnswer{
				"codex":  {Models: []drivers.Model{drivers.Model(opusHigh), drivers.Model(sonnetHigh)}, Err: errors.New("exit status 1:\r\nsigned out")},
				"claude": answer(opusHigh, accepted),
			},
			want: []verdict{
				{pipeline.OK, usage.ModelSupport{Harness: "claude", Model: opusHigh, Places: []string{"c"}}},
				{pipeline.Fail, usage.ModelSupport{Harness: "codex", Unread: "exit status 1: signed out"}},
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
		"no answer of the harness": {},
		"an answer about another effort of the model": {"claude": {
			Models: []drivers.Model{{Name: "opus", Effort: "low"}}, Checks: []drivers.ModelCheck{{}},
		}},
		"fewer checks than models": {"claude": {Models: []drivers.Model{drivers.Model(asked)}}},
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
