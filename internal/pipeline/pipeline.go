package pipeline

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/workflow"
)

// VisitEdge is one concrete transition recorded when a visit ended.
type VisitEdge struct {
	From          string
	TransitionIdx int
	To            string
}

// BriefItem is one ordered entry of a VisitBrief; its kinds are those of workflow.BriefItem.
type BriefItem struct {
	Kind  string
	Value string
}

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
	Items            []BriefItem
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

// MatchedLaunch pairs a live model lane with its matched active LaunchReport (nil if not yet opened or reported).
type MatchedLaunch struct {
	Model  string
	Report *LaunchReport
}

// Visit is one stay of a task at a step; Left is zero while the task stands there.
type Visit struct {
	Step     string
	Round    int
	Entered  time.Time
	Left     time.Time
	Outcome  string
	Commit   string
	Worktree string
	Edges    []VisitEdge
	Briefs   []VisitBrief
	Reports  []LaunchReport
}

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

// Ended reports whether the task has reached an exit.
func (t *Task) Ended() bool {
	return t.Started() && t.CurrentVisit() == nil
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
			if st, ok := g.Step(v.Step); ok && st.Kind == workflow.KindGate && v.Outcome != "" {
				clear(taken)
			}
		}
		for _, e := range v.Edges {
			taken[workflow.TransitionKey{From: e.From, Idx: e.TransitionIdx}]++
		}
	}
	return taken
}

// MatchLaunchReports matches active (non-superseded) launch reports for slot against the live model list,
// ordered by monotonic Seq.
func MatchLaunchReports(reports []LaunchReport, slot string, liveModels []string) []MatchedLaunch {
	var active []LaunchReport
	for _, r := range reports {
		if r.Slot == slot && !r.Superseded {
			active = append(active, r)
		}
	}
	slices.SortFunc(active, func(a, b LaunchReport) int {
		return a.Seq - b.Seq
	})

	if len(liveModels) == 1 {
		model := liveModels[0]
		var openAny, openModel, doneAny, doneModel *LaunchReport
		for i := range active {
			r := &active[i]
			if r.Outcome == "" {
				openAny = r
				if r.Model == model {
					openModel = r
				}
			} else {
				doneAny = r
				if r.Model == model {
					doneModel = r
				}
			}
		}
		var best *LaunchReport
		switch {
		case openModel != nil:
			best = openModel
		case doneModel != nil:
			best = doneModel
		case openAny != nil:
			best = openAny
		case doneAny != nil:
			best = doneAny
		}
		return []MatchedLaunch{{Model: model, Report: best}}
	}

	out := make([]MatchedLaunch, 0, len(liveModels))
	for _, m := range liveModels {
		var openRow, doneRow *LaunchReport
		for i := range active {
			r := &active[i]
			if r.Model != m {
				continue
			}
			if r.Outcome == "" {
				openRow = r
			} else {
				doneRow = r
			}
		}
		best := doneRow
		if openRow != nil {
			best = openRow
		}
		out = append(out, MatchedLaunch{Model: m, Report: best})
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

func leavesGroup(edges []VisitEdge, group string, g *workflow.Graph) bool {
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

// Untouched reports whether the task has not started or has not left the step it was created at.
func (t *Task) Untouched() bool {
	return !t.Started() || (len(t.Visits) == 1 && t.Visits[0].Outcome == "")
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

// CheckBlockers validates taskID and blockers, deduplicates and sorts them, and refuses missing blockers or cycles.
func (st *State) CheckBlockers(taskID string, blockers []string) ([]string, error) {
	if err := CheckID(taskID); err != nil {
		return nil, err
	}
	clean := make([]string, 0, len(blockers))
	seen := make(map[string]bool, len(blockers))
	for _, b := range blockers {
		if err := CheckID(b); err != nil {
			return nil, err
		}
		if seen[b] {
			continue
		}
		seen[b] = true
		clean = append(clean, b)
	}
	sort.Strings(clean)
	for _, b := range clean {
		if b == taskID {
			return nil, fmt.Errorf("dependency cycle: %s -> %s", taskID, b)
		}
	}
	for _, b := range clean {
		if _, ok := st.Tasks[b]; !ok {
			return nil, fmt.Errorf("blocker task %s does not exist", b)
		}
	}
	visited := make(map[string]bool)
	var findPath func(cur string) []string
	findPath = func(cur string) []string {
		if cur == taskID {
			return []string{taskID}
		}
		if visited[cur] {
			return nil
		}
		visited[cur] = true
		t := st.Tasks[cur]
		if t == nil {
			return nil
		}
		nexts := slices.Clone(t.Blockers)
		sort.Strings(nexts)
		for _, next := range nexts {
			if tail := findPath(next); tail != nil {
				return append([]string{cur}, tail...)
			}
		}
		return nil
	}
	for _, b := range clean {
		if path := findPath(b); path != nil {
			cycle := append([]string{taskID}, path...)
			return nil, fmt.Errorf("dependency cycle: %s", strings.Join(cycle, " -> "))
		}
	}
	return clean, nil
}

// UnfinishedBlockers returns the sorted unique IDs from blockers that are missing or have not reached an exit.
func (st *State) UnfinishedBlockers(blockers []string) []string {
	var out []string
	seen := make(map[string]bool, len(blockers))
	for _, b := range blockers {
		if seen[b] {
			continue
		}
		seen[b] = true
		t := st.Tasks[b]
		if t == nil || !t.Ended() {
			out = append(out, b)
		}
	}
	sort.Strings(out)
	return out
}

// Dependents returns the sorted IDs of tasks whose blockers include taskID.
func (st *State) Dependents(taskID string) []string {
	var out []string
	for id, t := range st.Tasks {
		if slices.Contains(t.Blockers, taskID) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
