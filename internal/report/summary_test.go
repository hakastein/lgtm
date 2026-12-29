package report_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/report"
)

func toYAML(t *testing.T, summary any) string {
	t.Helper()
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	require.NoError(t, enc.Encode(summary))
	return b.String()
}

func TestSummaryOfARunGivesItsTotalsAndARowForEachTaskRoleModelAndStep(t *testing.T) {
	r := &report.Report{
		Repo:    "/repo",
		Started: t0.Add(999 * time.Millisecond),
		Totals: report.Totals{Sessions: 7, Unread: 3, Requests: 60, Unpriced: 9, Cost: 26.016, ActiveMs: 11_092_999, WaitMs: 9_000_000,
			Tokens:     report.Tokens{Input: 5431847, Output: 676634, CacheRead: 74259612, CacheWrite: 177872, CacheWrite1h: 1000, Reasoning: 2000},
			Unrecorded: []string{"reasoning", "cacheWrite", "output", "cacheRead", "input"}},
		Orchestrator: report.Totals{Sessions: 1, Unread: 1, Unpriced: 4, Cost: 4.004, ActiveMs: 60_000, WaitMs: 7_261_999},
		Unbriefed:    report.Totals{Sessions: 2, Cost: 1.004, ActiveMs: 1_000},
		Tasks: []report.Task{
			{ID: "68", Workflow: "supervised-task", Step: "done", OwnerMs: 82_316_999,
				Totals: report.Totals{Sessions: 3, Unread: 2, Unpriced: 5, Cost: 20.004, ActiveMs: 11_030_999}},
			{ID: "known-from-a-brief-only", Totals: report.Totals{Sessions: 1, Cost: 1.004, ActiveMs: 1_000}},
		},
		Roles: []report.Group{
			{Name: "reviewer", Totals: report.Totals{Sessions: 3, Unread: 2, Unpriced: 5, Cost: 19.004, ActiveMs: 1_000}},
			{Name: "developer", Totals: report.Totals{Sessions: 1, Cost: 2.004, ActiveMs: 1_000}},
		},
		Models: []report.Group{
			{Name: "opus", Totals: report.Totals{Sessions: 5, Requests: 51, Cost: 26.016}},
			{Name: "local", Totals: report.Totals{Sessions: 2, Requests: 9, Unpriced: 9}},
		},
		Steps: []report.Step{{Name: "review", Visits: 6, Ms: 10_590_999}, {Name: "done", Visits: 1}},
	}

	assert.Equal(t, `repo: /repo
started: 2026-12-01T10:00:00Z
sessions: 7
unread: 3
unpriced: 9
cost: 26.02
active: 3h4m52s
owner-wait: 2h1m1s
tokens: {input: 5431847, output: 676634, cache-read: 74259612, cache-write: 177872}
unrecorded: [input, output, cache-read, cache-write]
orchestrator: {sessions: 1, unread: 1, unpriced: 4, cost: 4, active: 1m0s}
unbriefed: {sessions: 2, cost: 1, active: 1s}
tasks:
  - {task: "68", workflow: supervised-task, step: done, sessions: 3, unread: 2, unpriced: 5, cost: 20, active: 3h3m50s, gate: 22h51m56s}
  - {task: known-from-a-brief-only, sessions: 1, cost: 1, active: 1s, gate: 0s}
roles:
  - {role: reviewer, sessions: 3, unread: 2, unpriced: 5, cost: 19}
  - {role: developer, sessions: 1, cost: 2}
models:
  - {model: opus, requests: 51, cost: 26.02}
  - {model: local, requests: 9, unpriced: 9, cost: 0}
steps:
  - {step: review, visits: 6, time: 2h56m30s}
  - {step: done, visits: 1, time: 0s}
`, toYAML(t, r.Summary()))
}

func TestSummaryOfARepositoryWithoutARunIsEmpty(t *testing.T) {
	r := &report.Report{Repo: "/repo"}

	assert.Equal(t, `repo: /repo
sessions: 0
cost: 0
active: 0s
owner-wait: 0s
tokens: {input: 0, output: 0, cache-read: 0, cache-write: 0}
orchestrator: {sessions: 0, cost: 0, active: 0s}
unbriefed: {sessions: 0, cost: 0, active: 0s}
tasks: []
roles: []
models: []
steps: []
`, toYAML(t, r.Summary()))
}

func TestSummaryOfATaskGroupsItsOwnSessionsByRoleAndItsOwnVisitsByStep(t *testing.T) {
	session := func(task, role string, totals report.Totals) report.Session {
		totals.Sessions = 1
		return report.Session{Kind: report.Role, Task: task, Role: role, Totals: totals}
	}
	tokens := report.Tokens{Input: 5431847, Output: 676634, CacheRead: 74259612, CacheWrite: 177872, CacheWrite1h: 1000, Reasoning: 2000}
	r := &report.Report{
		StepOrder: []string{"work", "review", "approval"},
		Tasks: []report.Task{
			{ID: "68", Workflow: "feature", Step: "done", OwnerMs: 5_999,
				Visits: []report.Visit{{Step: "triage", Ms: 1_000}, {Step: "audit", Ms: 2_000}, {Step: "review", Ms: 90_600},
					{Step: "work", Ms: 3_000}, {Step: "review", Ms: 90_600}, {Step: "approval", Ms: 5_999}},
				Totals: report.Totals{Sessions: 5, Unread: 1, Unpriced: 4, Cost: 9.508, ActiveMs: 181_200, Tokens: tokens,
					Unrecorded: []string{"reasoning", "cacheRead", "cacheWrite1h"}}},
			{ID: "69", Workflow: "feature", Step: "work", Visits: []report.Visit{{Step: "work", Ms: 7_000}},
				Totals: report.Totals{Sessions: 1, Cost: 50}},
		},
		Sessions: []report.Session{
			session("68", "writer", report.Totals{Unpriced: 1}),
			session("68", "developer", report.Totals{Cost: 1.004, ActiveMs: 90_600, Tokens: tokens}),
			session("69", "developer", report.Totals{Cost: 50}),
			session("68", "analyst", report.Totals{Unpriced: 3}),
			session("68", "reviewer", report.Totals{Cost: 7.5, Unread: 1, Unrecorded: []string{"reasoning", "cacheRead"}}),
			session("68", "developer", report.Totals{Cost: 1.004, ActiveMs: 90_600, Unrecorded: []string{"cacheWrite1h"}}),
		},
	}

	summary, ok := r.TaskSummary("68")

	require.True(t, ok)
	assert.Equal(t, `task: "68"
workflow: feature
step: done
sessions: 5
unread: 1
unpriced: 4
cost: 9.51
active: 3m1s
gate: 5s
tokens: {input: 5431847, output: 676634, cache-read: 74259612, cache-write: 177872}
unrecorded: [cache-read]
roles:
  - {role: reviewer, sessions: 1, unread: 1, cost: 7.5}
  - {role: developer, sessions: 2, cost: 2.01}
  - {role: analyst, sessions: 1, unpriced: 3, cost: 0}
  - {role: writer, sessions: 1, unpriced: 1, cost: 0}
steps:
  - {step: work, visits: 1, time: 3s}
  - {step: review, visits: 2, time: 3m1s}
  - {step: approval, visits: 1, time: 5s}
  - {step: audit, visits: 1, time: 2s}
  - {step: triage, visits: 1, time: 1s}
`, toYAML(t, summary))

	_, ok = r.TaskSummary("70")
	assert.False(t, ok, "the report holds no task 70")
}

func TestSummaryOfATaskWithoutWorkflowStepOrSessionsKeepsOnlyItsTotalsAndEmptyLists(t *testing.T) {
	r := &report.Report{Tasks: []report.Task{{ID: "T-1"}}}

	summary, ok := r.TaskSummary("T-1")

	require.True(t, ok)
	assert.Equal(t, `task: T-1
sessions: 0
cost: 0
active: 0s
gate: 0s
tokens: {input: 0, output: 0, cache-read: 0, cache-write: 0}
roles: []
steps: []
`, toYAML(t, summary))
}
