package pipeline

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/hakastein/lgtm/internal/machine"
)

// Task is where one task stands.
type Task struct {
	Step string
	// Round counts the task's entries into Step, this one included.
	Round int
	// VerifiedBranch and VerifiedCommit record the git branch and HEAD verified at the last PASS.
	VerifiedBranch string
	VerifiedCommit string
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
}

// Taken counts the transitions of m the task took since the owner last decided at an owner step, keyed by edge:
// the owner's decision starts every limit anew.
func (t *Task) Taken(m *machine.Machine) map[machine.Edge]int {
	taken := map[machine.Edge]int{}
	for _, mv := range t.moves() {
		if from, _ := m.State(mv.From); from.Meta.By == machine.Owner {
			clear(taken)
		}
		edges, _ := m.Edges(mv)
		for _, e := range edges {
			taken[e]++
		}
	}
	return taken
}

// Last returns the move that brought the task to its step, and false for a task at its first step.
func (t *Task) Last() (machine.Move, bool) {
	moves := t.moves()
	if len(moves) == 0 {
		return machine.Move{}, false
	}
	return moves[len(moves)-1], true
}

// Untouched reports whether the task still stands at the step it was created at, with no event taken.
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

// Start returns a new task that entered the initial step of m at now.
func Start(m *machine.Machine, now time.Time) *Task {
	task := &Task{}
	task.enter(m.Start(), m, now)
	return task
}

// CheckID refuses what cannot be a task ID. The empty ID is the run's own, so it names no task.
func CheckID(id string) error {
	if id == "" {
		return errors.New("the task ID is empty")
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

// Advance moves the task by the event its step ended with.
func (st *State) Advance(id, event string, m *machine.Machine) (*Task, error) {
	task, err := st.Find(id)
	if err != nil {
		return nil, err
	}
	next, err := m.Next(task.Step, event, task.Taken(m))
	if err != nil {
		return nil, fmt.Errorf("task %s: %w", id, err)
	}
	now := st.Now()
	if n := len(task.Visits); n > 0 {
		task.Visits[n-1].Left, task.Visits[n-1].Outcome = now, event
	}
	task.enter(next, m, now)
	return task, nil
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
