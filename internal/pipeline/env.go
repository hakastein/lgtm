package pipeline

import (
	"fmt"
	"slices"
	"time"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

// Env is what surrounds a task while it is read or changed: its ID, its repository, the workflow it was created on and
// the settings of the moment. A method that returns an error may leave the task half-changed: drop that task.
type Env struct {
	ID           string
	Repo         string
	Snap         *workflow.Snapshot
	Settings     *settings.Settings
	Orchestrator string
}

func (e Env) root() string { return rundir.Root(e.Repo) }

// Harness returns the harness driver for (wf, step, slot, role): the most specific selector in settings,
// else the orchestrator's session harness, else empty.
func (e Env) Harness(wf, step, slot, role string) string {
	if h := e.Settings.ResolveHarness(wf, step, slot, role); h != "" {
		return h
	}
	return e.Orchestrator
}

func (e Env) models(wf, step, slot, role string) ([]settings.Model, error) {
	models := e.Settings.ResolveModels(wf, step, slot, role)
	if len(models) == 0 {
		return nil, fmt.Errorf("no models configured for role %q (slot %q) at step %q; set models.%s or models.default", role, slot, step, role)
	}
	return models, nil
}

func (e Env) context(t *Task, worktree string) workflow.TaskContext {
	taskFile, _ := rundir.TaskFile(e.root(), e.ID)
	var history []workflow.HistoryEntry
	for _, v := range t.History() {
		reports := make([]workflow.HistoryReport, len(v.Reports))
		for i, r := range v.Reports {
			reports[i] = workflow.HistoryReport{
				Seq:        r.Seq,
				Slot:       r.Slot,
				Attempt:    r.Attempt,
				Role:       r.Role,
				Model:      r.Model,
				BriefPath:  r.BriefPath,
				AnswerPath: r.AnswerPath,
				Outcome:    r.Outcome,
				Reason:     r.Reason,
				Reroute:    r.RerouteWorkflow,
				Superseded: r.Superseded,
			}
		}
		history = append(history, workflow.HistoryEntry{
			Step:    v.Step,
			Round:   v.Round,
			Outcome: v.Outcome,
			Entered: isoTime(v.Entered),
			Left:    isoTime(v.Left),
			Edges:   slices.Clone(v.Edges),
			Reports: reports,
		})
	}
	return workflow.TaskContext{
		ID:         e.ID,
		Workflow:   t.Workflow,
		Reason:     t.Reason,
		Step:       t.Step,
		Round:      t.Round,
		Repo:       e.Repo,
		RunDir:     e.root(),
		Worktree:   worktree,
		TaskFile:   taskFile,
		History:    history,
		Answers:    t.AnswersByStep(),
		AllAnswers: t.Answers(""),
	}
}

// isoTime prints t the way toISOString of JavaScript does.
func isoTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}
