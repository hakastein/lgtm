package pipeline

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/rundir"
)

// Task is where one task stands.
type Task struct {
	Step string
	// Round counts the task's entries into Step, this one included.
	Round int
	// Visits are the steps the task entered, the current one last; a final step gets no visit.
	Visits []Visit
}

// Visit is one stay of a task at a step; Left is zero while the task stands there.
type Visit struct {
	Step    string
	Round   int
	Entered time.Time
	Left    time.Time
	Outcome string
	// Commit is the HEAD of the task's working tree when a step on the task's branch ended; empty for other steps,
	// when git could not read HEAD at a step that did not end with PASS, outside git, and in history stored before
	// LGTM recorded it.
	Commit string
}

// Pass is the one event the engine gives a meaning: the step verified the commit its branch stands at.
const Pass = "PASS"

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

// VerifiedCommit returns the commit the nearest ended step on the task's branch verified with PASS, and "" when that
// step ended with another event. Steps off the branch are passed over: they leave the branch as it was.
func (t *Task) VerifiedCommit(m *machine.Machine) string {
	history := t.History()
	for i := len(history) - 1; i >= 0; i-- {
		v := history[i]
		if !m.Branch(v.Step) {
			continue
		}
		if v.Outcome == Pass {
			return v.Commit
		}
		return ""
	}
	return ""
}

// Taken counts the transitions of m the task took since the owner last decided at an owner step, keyed by edge:
// the owner's decision starts every limit anew.
func (t *Task) Taken(m *machine.Machine) map[machine.Edge]int {
	taken := map[machine.Edge]int{}
	for _, mv := range t.moves() {
		if from, _ := m.State(mv.From); from.Meta.By == machine.Owner {
			clear(taken)
		}
		edges, _ := m.Edges(mv, taken)
		for _, e := range edges {
			taken[e]++
		}
	}
	return taken
}

// Continues returns the earlier candidate visits whose agent the current launch of role may continue, newest first,
// before the caller checks which brief exists on disk: visits of steps seating role with the same persistent value,
// back to where the task left the step's group for PersistentGroup, or to the task's start for PersistentTask.
func (t *Task) Continues(m *machine.Machine, role string) []Visit {
	state, _ := m.State(t.Step)
	if state.Meta.Persistent == nil || !slices.Contains(state.Meta.Roles, role) {
		return nil
	}
	keep, group := *state.Meta.Persistent, m.Group(t.Step)
	if keep != machine.PersistentGroup && keep != machine.PersistentTask {
		return nil
	}
	start := 0
	if keep == machine.PersistentGroup {
		taken := map[machine.Edge]int{}
		for i := 0; i < len(t.Visits)-1; i++ {
			mv := machine.Move{From: t.Visits[i].Step, Event: t.Visits[i].Outcome, To: t.Visits[i+1].Step}
			if from, _ := m.State(mv.From); from.Meta.By == machine.Owner {
				clear(taken)
			}
			if m.Leaves(mv, group, taken) {
				start = i + 1
			}
			edges, _ := m.Edges(mv, taken)
			for _, e := range edges {
				taken[e]++
			}
		}
	}
	var out []Visit
	for i := len(t.Visits) - 2; i >= start; i-- {
		v := t.Visits[i]
		s, _ := m.State(v.Step)
		if s.Meta.Persistent != nil && *s.Meta.Persistent == keep && slices.Contains(s.Meta.Roles, role) && (keep == machine.PersistentTask || m.Group(v.Step) == group) {
			out = append(out, v)
		}
	}
	return out
}

// Last returns the move that brought the task to its step, and false for a task at its first step.
func (t *Task) Last() (machine.Move, bool) {
	moves := t.moves()
	if len(moves) == 0 {
		return machine.Move{}, false
	}
	return moves[len(moves)-1], true
}

func (t *Task) Untouched() bool {
	return len(t.Visits) == 1 && t.Visits[0].Outcome == ""
}

func (t *Task) moves() []machine.Move {
	var out []machine.Move
	for i := 1; i < len(t.Visits); i++ {
		out = append(out, machine.Move{From: t.Visits[i-1].Step, Event: t.Visits[i-1].Outcome, To: t.Visits[i].Step})
	}
	if n := len(t.Visits); n > 0 && t.Visits[n-1].Outcome != "" {
		out = append(out, machine.Move{From: t.Visits[n-1].Step, Event: t.Visits[n-1].Outcome, To: t.Step})
	}
	return out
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

func Start(m *machine.Machine, now time.Time) *Task {
	task := &Task{}
	task.enter(m.Start(), m, now)
	return task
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

// Advance moves the task by the event its step ended with and returns it; it refuses an unknown task or an event the
// step does not take. head reads the commit of the task's working tree, nil outside git. At a step on the task's
// branch PASS is refused when head fails or the commit differs from a non-empty VerifiedCommit.
func (st *State) Advance(id, event string, m *machine.Machine, head func() (string, error)) (*Task, error) {
	task, err := st.Find(id)
	if err != nil {
		return nil, err
	}
	next, err := m.Next(task.Step, event, task.Taken(m))
	if err != nil {
		return nil, fmt.Errorf("task %s: %w", id, err)
	}
	var commit string
	if head != nil && m.Branch(task.Step) {
		var headErr error
		if commit, headErr = head(); headErr != nil {
			if event == Pass {
				return nil, fmt.Errorf("task %s: %s at %s: %w", id, event, task.Step, headErr)
			}
			commit = ""
		} else if event == Pass {
			if verified := task.VerifiedCommit(m); verified != "" && verified != commit {
				return nil, refusal(id, task.Step, commit, verified, m)
			}
		}
	}
	now := st.Now()
	if n := len(task.Visits); n > 0 {
		task.Visits[n-1].Left, task.Visits[n-1].Outcome, task.Visits[n-1].Commit = now, event, commit
	}
	task.enter(next, m, now)
	return task, nil
}

func refusal(id, step, commit, verified string, m *machine.Machine) error {
	msg := fmt.Sprintf("task %s: %s at %s is for %s, but %s was verified before it; bring the branch back to it",
		id, Pass, step, short(commit), short(verified))
	others := slices.DeleteFunc(m.Events(step), func(e string) bool { return e == Pass })
	if len(others) > 0 {
		msg += ", or end the step with another event: " + strings.Join(others, " or ")
	}
	return errors.New(msg)
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

func (t *Task) enter(step string, m *machine.Machine, now time.Time) {
	t.Step = step
	if state, _ := m.State(step); state.Final() {
		t.Round = 0
		return
	}
	t.Round = 1
	for _, v := range t.Visits {
		if v.Step == step {
			t.Round++
		}
	}
	t.Visits = append(t.Visits, Visit{Step: step, Round: t.Round, Entered: now})
}
