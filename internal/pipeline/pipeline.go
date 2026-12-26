package pipeline

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/workflow"
)

// VisitBrief is a stored instruction block computed once upon entering a step.
type VisitBrief struct {
	Seq       int
	Kind      string // "slot", "gate", "helper"
	ParentSeq *int
	Slot      string
	Role      string
	Soul      string
	// ResumeRole names the role whose last kept agent this launch continues; a brief with one is kept itself.
	ResumeRole       string
	ResumeInWorkflow bool
	Interactive      bool
	Items            []workflow.BriefItem
}

// LaunchReport records one launch attempt (open or reported) of a slot during a visit.
// Keyed by (visit_seq, slot, seq) with monotonic seq per (visit_seq, slot) and per-(slot, nameModel) file attempt.
type LaunchReport struct {
	Seq             int
	Slot            string
	Attempt         int
	Role            string
	Model           string
	BriefPath       string
	AnswerPath      string
	Outcome         string
	Reason          string
	RerouteWorkflow string
	Superseded      bool
	ReportedAt      time.Time
}

// Visit is one stay of a task at a step; Left is zero while the task stands there.
type Visit struct {
	Step    string
	Round   int
	Entered time.Time
	Left    time.Time
	Outcome string
	// MoveReason is why lgtm task move ended the visit; empty when the workflow did.
	MoveReason string
	Commit     string
	Worktree   string
	Edges      []workflow.Edge
	Briefs     []VisitBrief
	Reports    []LaunchReport
}

// Moved tells whether lgtm task move ended the visit.
func (v Visit) Moved() bool { return v.MoveReason != "" }

// Task is where one task stands and its snapshotted workflow metadata and history.
type Task struct {
	Workflow        string
	WorkflowFile    string
	WorkflowDigest  string
	StartStep       string
	Reason          string
	SDKVersion      int
	RerouteWorkflow string
	Step            string
	// Round counts the task's entries into Step, this one included; 0 at a final exit or while unstarted.
	Round int
	// Visits are the steps the task entered, the current one last; an exit gets no visit.
	Visits []Visit
	// Blockers are the sorted unique IDs of tasks that must reach an exit before this task starts.
	Blockers []string
}

// Started reports whether the task has entered its workflow.
func (t *Task) Started() bool {
	return t.Step != ""
}

// History returns the visits the task ended, oldest first.
func (t *Task) History() []Visit {
	var out []Visit
	for _, v := range t.Visits {
		if v.Outcome != "" {
			out = append(out, v)
		}
	}
	return out
}

// CurrentVisit returns the currently open visit, or nil while the task is unstarted or after it has ended.
func (t *Task) CurrentVisit() *Visit {
	if n := len(t.Visits); n > 0 && t.Visits[n-1].Outcome == "" {
		return &t.Visits[n-1]
	}
	return nil
}

// Taken sums stored Visit.Edges since the last ended gate; the owner's decision at a gate resets all earlier loop
// counts.
func (t *Task) Taken(g *workflow.Graph) map[workflow.TransitionKey]int {
	taken := map[workflow.TransitionKey]int{}
	for _, v := range t.Visits {
		if v.Outcome == "" && len(v.Edges) == 0 {
			continue
		}
		if g != nil {
			if st, ok := g.Step(v.Step); ok && st.Kind == workflow.KindGate && v.Outcome != "" && !v.Moved() {
				clear(taken)
			}
		}
		for _, e := range v.Edges {
			taken[workflow.TransitionKey{From: e.From, Idx: e.TransitionIdx}]++
		}
	}
	return taken
}

// matchReports lets a slot down to one model take over the report of a model it no longer runs: the owner who swaps the
// model of a running launch does not lose it. A relaunch still open goes first, or its answer would never be waited for.
func matchReports(reports []LaunchReport, slot string, models []string) []*LaunchReport {
	out := make([]*LaunchReport, len(models))
	bySeq := slices.SortedFunc(slices.Values(reports), func(a, b LaunchReport) int { return a.Seq - b.Seq })
	for i, model := range models {
		var own, inherited *LaunchReport
		for _, r := range bySeq {
			switch {
			case r.Slot != slot || r.Superseded:
			case r.Model == model:
				own = &r
			case len(models) == 1 && (inherited == nil || r.Outcome == "" || inherited.Outcome != ""):
				inherited = &r
			}
		}
		out[i] = cmp.Or(own, inherited)
	}
	return out
}

// AnswersByStep are the active answers of every step that has any.
func (t *Task) AnswersByStep() map[string][]string {
	out := map[string][]string{}
	for _, v := range t.Visits {
		if list := t.Answers(v.Step); len(list) > 0 {
			out[v.Step] = list
		}
	}
	return out
}

// Answers returns active (non-superseded, reported, non-empty path) answer paths across visits in order of
// (visit_seq, slot seq, report.seq). When step is empty, all steps are included.
func (t *Task) Answers(step string) []string {
	var out []string
	for _, v := range t.Visits {
		if step != "" && v.Step != step {
			continue
		}
		slotOrder := map[string]int{}
		for _, b := range v.Briefs {
			if b.Kind == "slot" {
				slotOrder[b.Slot] = b.Seq
			}
		}
		var rows []LaunchReport
		for _, r := range v.Reports {
			if !r.Superseded && r.Outcome != "" && r.AnswerPath != "" {
				rows = append(rows, r)
			}
		}
		slices.SortFunc(rows, func(a, b LaunchReport) int {
			oa, oka := slotOrder[a.Slot]
			ob, okb := slotOrder[b.Slot]
			if oka && okb && oa != ob {
				return oa - ob
			}
			if oka != okb {
				if oka {
					return -1
				}
				return 1
			}
			if a.Seq != b.Seq {
				return a.Seq - b.Seq
			}
			if a.Slot < b.Slot {
				return -1
			}
			if a.Slot > b.Slot {
				return 1
			}
			return 0
		})
		for _, r := range rows {
			out = append(out, r.AnswerPath)
		}
	}
	return out
}

// Resume finds the brief of the newest kept agent of role and model to continue: a non-superseded, reported launch
// whose brief resumes a role (when model is empty, any model matches). With inWorkflow it stops at any visit outside
// the nested workflow of the current step and at any edge that leaves or re-enters that workflow.
func (t *Task) Resume(role, model string, inWorkflow bool, g *workflow.Graph) string {
	group := ""
	if g != nil {
		if st, ok := g.Step(t.Step); ok {
			group = st.Parent
		}
	}
	start := len(t.Visits) - 1
	if start >= 0 && t.Visits[start].Outcome == "" {
		start--
	}
	for i := start; i >= 0; i-- {
		v := t.Visits[i]
		if inWorkflow && group != "" {
			if g == nil || !g.InWorkflow(v.Step, group) {
				break
			}
			if leavesGroup(v.Edges, group, g) {
				break
			}
		}
		keptSlots := map[string]bool{}
		for _, b := range v.Briefs {
			if b.Kind == "slot" && b.Role == role && b.ResumeRole != "" {
				keptSlots[b.Slot] = true
			}
		}
		if len(keptSlots) == 0 {
			continue
		}
		var best *LaunchReport
		for j := range v.Reports {
			r := &v.Reports[j]
			if r.Superseded || r.Outcome == "" || r.BriefPath == "" {
				continue
			}
			if !keptSlots[r.Slot] {
				continue
			}
			if r.Role != "" && r.Role != role {
				continue
			}
			if model != "" && r.Model != model {
				continue
			}
			if best == nil || r.Seq > best.Seq {
				best = r
			}
		}
		if best != nil {
			return best.BriefPath
		}
	}
	return ""
}

func leavesGroup(edges []workflow.Edge, group string, g *workflow.Graph) bool {
	for _, e := range edges {
		if e.From == group {
			return true
		}
		if st, ok := g.Step(e.To); ok {
			if st.Kind == workflow.KindExit && st.Parent == group {
				return true
			}
		}
		if !g.InWorkflow(e.To, group) {
			return true
		}
	}
	return false
}

// State is every task of the run.
type State struct {
	Tasks map[string]*Task
	Now   func() time.Time
}

func NewState(tasks map[string]*Task) *State {
	if tasks == nil {
		tasks = map[string]*Task{}
	}
	return &State{Tasks: tasks, Now: time.Now}
}

// IDs returns the tasks in a stable order.
func (st *State) IDs() []string {
	ids := make([]string, 0, len(st.Tasks))
	for id := range st.Tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// CheckID refuses what cannot be a task ID: empty (the run's own ID) or a name rundir.Segment refuses.
func CheckID(id string) error {
	if id == "" {
		return errors.New("the task ID is empty")
	}
	if err := rundir.Segment(id); err != nil {
		return fmt.Errorf("task ID %w", err)
	}
	return nil
}

// Find returns the task, and refuses a task the run does not have: only creating a task brings it into being.
func (st *State) Find(id string) (*Task, error) {
	if err := CheckID(id); err != nil {
		return nil, err
	}
	if task, ok := st.Tasks[id]; ok {
		return task, nil
	}
	return nil, fmt.Errorf("task %s does not exist", id)
}
