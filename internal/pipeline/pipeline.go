// Package pipeline keeps where each task of a run stands and moves it from one
// step to the next.
package pipeline

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/settings"
)

// Steps a task goes through. The settings seat roles at design, design-review,
// development, review and qa; approval and landing belong to the owner and the
// orchestrator; gate waits for the owner's decision; done is the end.
const (
	Design       = "design"
	DesignReview = "design-review"
	Approval     = "approval"
	Development  = "development"
	Review       = "review"
	QA           = "qa"
	Landing      = "landing"
	Gate         = "gate"
	Done         = "done"
)

// Outcomes of a step.
const (
	Pass   = "pass"   // the step is finished, go on
	Fix    = "fix"    // review or qa found something for the developer
	Change = "change" // the design has to change
)

var Outcomes = []string{Pass, Fix, Change}

// Task is where one task stands.
type Task struct {
	Step string
	// Round counts the review rounds the task has entered.
	Round int
	// From is the step a gate was reached from.
	From string
	// Visits are the steps the task entered, the current one last.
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

// Task returns the task, entering it at its first step when it is new.
func (st *State) Task(id string, s *settings.Settings) *Task {
	if task, ok := st.Tasks[id]; ok {
		return task
	}
	task := &Task{}
	task.enter(forward(Design, s), st.Now())
	st.Tasks[id] = task
	return task
}

// Advance moves the task by the outcome of its current step.
func (st *State) Advance(id, outcome string, s *settings.Settings) (*Task, error) {
	task, ok := st.Tasks[id]
	if !ok {
		return nil, fmt.Errorf("task %s has not started", id)
	}
	next, err := task.next(outcome, s)
	if err != nil {
		return nil, fmt.Errorf("task %s: %w", id, err)
	}
	now := st.Now()
	if n := len(task.Visits); n > 0 {
		task.Visits[n-1].Left, task.Visits[n-1].Outcome = now, outcome
	}
	if next == Gate {
		task.From = task.Step
	} else if task.Step == Gate {
		task.From = ""
	}
	task.enter(next, now)
	return task, nil
}

func (t *Task) enter(step string, now time.Time) {
	switch step {
	case Review:
		t.Round++
	case Design:
		t.Round = 0 // a changed design is reviewed from the first round
	}
	t.Step = step
	if step != Done {
		t.Visits = append(t.Visits, Visit{Step: step, Round: t.Round, Entered: now})
	}
}

func (t *Task) next(outcome string, s *settings.Settings) (string, error) {
	hasDesign := len(s.Pipeline[Design]) > 0
	toDeveloper := func() string {
		if t.Round >= s.ReviewRounds {
			return Gate
		}
		return forward(Development, s)
	}
	refuse := func(allowed ...string) (string, error) {
		return "", fmt.Errorf("%s takes %s, not %q", t.Step, strings.Join(allowed, " or "), outcome)
	}

	switch t.Step {
	case Design, DesignReview:
		if outcome == Pass {
			return forward(after(t.Step), s), nil
		}
		return refuse(Pass)
	case Approval:
		switch outcome {
		case Pass:
			return forward(Development, s), nil
		case Change:
			return Design, nil
		}
		return refuse(Pass, Change)
	case Development:
		switch {
		case outcome == Pass:
			return forward(Review, s), nil
		case outcome == Change && hasDesign:
			return Design, nil
		case hasDesign:
			return refuse(Pass, Change)
		}
		return refuse(Pass)
	case Review, QA:
		switch outcome {
		case Pass:
			return forward(after(t.Step), s), nil
		case Fix:
			return toDeveloper(), nil
		}
		return refuse(Pass, Fix)
	case Landing:
		if outcome == Pass {
			return Done, nil
		}
		return refuse(Pass)
	case Gate:
		switch {
		case outcome == Pass:
			return forward(after(t.From), s), nil
		case outcome == Fix:
			return forward(Development, s), nil
		case outcome == Change && hasDesign:
			return Design, nil
		case hasDesign:
			return refuse(Pass, Fix, Change)
		}
		return refuse(Pass, Fix)
	}
	return "", errors.New("the task is done")
}

var order = []string{Design, DesignReview, Approval, Development, Review, QA, Landing}

// NeedsGit reports whether the step works on the task's branch: development and every step after it.
func NeedsGit(step string) bool {
	return step == Gate || slices.Index(order, step) >= slices.Index(order, Development)
}

func after(step string) string {
	return order[slices.Index(order, step)+1]
}

// forward returns step, or the first step after it that has something to do:
// a seated step needs roles, approval needs a design.
func forward(step string, s *settings.Settings) string {
	for {
		switch step {
		case Design, DesignReview, Development, Review, QA:
			if len(s.Pipeline[step]) > 0 {
				return step
			}
		case Approval:
			if len(s.Pipeline[Design]) > 0 {
				return step
			}
		default:
			return step
		}
		step = after(step)
	}
}
