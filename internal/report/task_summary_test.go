package report_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/report"
)

func TestTaskSummaryGroupsTheSessionsOfTheTaskByRoleAndItsVisitsByStep(t *testing.T) {
	session := func(task, role string, totals report.Totals) report.Session {
		totals.Sessions = 1
		return report.Session{Kind: report.Role, Task: task, Role: role, Totals: totals}
	}
	task := report.Task{ID: "68", Workflow: "feature", Step: "done", OwnerMs: 40,
		Visits: []report.Visit{{Step: "triage", Ms: 1}, {Step: "audit", Ms: 2}, {Step: "review", Ms: 10},
			{Step: "work", Ms: 20}, {Step: "review", Ms: 30}, {Step: "approval", Ms: 40}},
		Totals: report.Totals{Sessions: 5, Unread: 1, Unpriced: 3, Cost: 1.5, Unrecorded: []string{"cacheWrite"}}}
	r := &report.Report{
		StepOrder: []string{"work", "rework", "review", "approval"},
		Tasks: []report.Task{
			{ID: "67", Visits: []report.Visit{{Step: "work", Ms: 500}}, Totals: report.Totals{Sessions: 1, Cost: 50}},
			task,
		},
		Sessions: []report.Session{
			session("68", "writer", report.Totals{Cost: 0.25}),
			session("68", "developer", report.Totals{Cost: 0.25, ActiveMs: 100, Tokens: report.Tokens{Input: 7}}),
			session("67", "developer", report.Totals{Cost: 50}),
			session("68", "analyst", report.Totals{Cost: 0.25, Unpriced: 3}),
			session("68", "reviewer", report.Totals{Cost: 0.25, Unread: 1}),
			session("68", "developer", report.Totals{Cost: 0.5, ActiveMs: 200, Unrecorded: []string{"cacheWrite"}}),
		},
	}

	summary, ok := r.TaskSummary("68")

	require.True(t, ok)
	assert.Equal(t, report.TaskSummary{
		Task: task,
		Roles: []report.Group{
			{Name: "developer", Totals: report.Totals{Sessions: 2, Cost: 0.75, ActiveMs: 300, Tokens: report.Tokens{Input: 7}, Unrecorded: []string{"cacheWrite"}}},
			{Name: "analyst", Totals: report.Totals{Sessions: 1, Cost: 0.25, Unpriced: 3}},
			{Name: "reviewer", Totals: report.Totals{Sessions: 1, Cost: 0.25, Unread: 1}},
			{Name: "writer", Totals: report.Totals{Sessions: 1, Cost: 0.25}},
		},
		Steps: []report.Step{{Name: "work", Visits: 1, Ms: 20}, {Name: "review", Visits: 2, Ms: 40}, {Name: "approval", Visits: 1, Ms: 40},
			{Name: "audit", Visits: 1, Ms: 2}, {Name: "triage", Visits: 1, Ms: 1}},
	}, summary)

	_, ok = r.TaskSummary("69")
	assert.False(t, ok, "the report holds no task 69")
}
