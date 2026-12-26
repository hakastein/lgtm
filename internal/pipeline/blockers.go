package pipeline

import (
	"fmt"
	"slices"
	"strings"
)

// TaskStatus is a task's lifecycle summary and sorted unique blocker IDs,
// without visit history, briefs, or launch reports.
type TaskStatus struct {
	Step       string
	VisitCount int
	HasOpen    bool
	Blockers   []string
}

// Started reports whether the task has entered its workflow.
func (s *TaskStatus) Started() bool {
	return s.Step != ""
}

// Ended reports whether the task has reached an exit.
func (s *TaskStatus) Ended() bool {
	return s.Started() && !s.HasOpen
}

func (s *TaskStatus) leftStartStep() bool {
	return s.Started() && (s.VisitCount != 1 || !s.HasOpen)
}

// BlockerGraph holds every task's lifecycle summary and dependency edges in a run. It decides which tasks may block,
// start and be deleted.
type BlockerGraph struct {
	Tasks map[string]*TaskStatus
}

// BlockerGraph projects st into a BlockerGraph without visit history or reports.
func (st *State) BlockerGraph() *BlockerGraph {
	tasks := make(map[string]*TaskStatus, len(st.Tasks))
	for id, t := range st.Tasks {
		tasks[id] = &TaskStatus{
			Step:       t.Step,
			VisitCount: len(t.Visits),
			HasOpen:    t.CurrentVisit() != nil,
			Blockers:   t.Blockers,
		}
	}
	return &BlockerGraph{Tasks: tasks}
}

func (g *BlockerGraph) find(id string) (*TaskStatus, error) {
	if err := CheckID(id); err != nil {
		return nil, err
	}
	if t, ok := g.Tasks[id]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("task %s does not exist", id)
}

// CheckBlockers returns the sorted unique blockers of a task that is new or has not started. Every blocker exists,
// and none of them waits for the task.
func (g *BlockerGraph) CheckBlockers(id string, blockers []string) ([]string, error) {
	if err := CheckID(id); err != nil {
		return nil, err
	}
	clean := slices.Compact(slices.Sorted(slices.Values(blockers)))
	for _, b := range clean {
		if err := CheckID(b); err != nil {
			return nil, err
		}
		if _, ok := g.Tasks[b]; !ok && b != id {
			return nil, fmt.Errorf("blocker task %s does not exist", b)
		}
	}
	visited := map[string]bool{}
	for _, b := range clean {
		if path := g.pathTo(id, b, visited); path != nil {
			return nil, fmt.Errorf("dependency cycle: %s -> %s", id, strings.Join(path, " -> "))
		}
	}
	return clean, nil
}

func (g *BlockerGraph) pathTo(target, from string, visited map[string]bool) []string {
	if from == target {
		return []string{target}
	}
	if visited[from] {
		return nil
	}
	visited[from] = true
	for _, next := range g.Tasks[from].Blockers {
		if tail := g.pathTo(target, next, visited); tail != nil {
			return append([]string{from}, tail...)
		}
	}
	return nil
}

// CheckBlock returns the sorted unique blockers to add to an existing task, which must not have started.
func (g *BlockerGraph) CheckBlock(id string, blockers []string) ([]string, error) {
	t, err := g.find(id)
	if err != nil {
		return nil, err
	}
	if t.Ended() {
		return nil, fmt.Errorf("cannot block task %s: already ended at %q", id, t.Step)
	}
	if t.Started() {
		return nil, fmt.Errorf("cannot block task %s: already started at step %q", id, t.Step)
	}
	return g.CheckBlockers(id, blockers)
}

// CheckStart refuses to start a task that has started or has a blocker that has not reached an exit.
func (g *BlockerGraph) CheckStart(id string) error {
	t, err := g.find(id)
	if err != nil {
		return err
	}
	if t.Started() {
		return fmt.Errorf("task %s has already started at step %q", id, t.Step)
	}
	var unfinished []string
	for _, b := range t.Blockers {
		switch blocker := g.Tasks[b]; {
		case !blocker.Started():
			unfinished = append(unfinished, b+" (blocked)")
		case !blocker.Ended():
			unfinished = append(unfinished, fmt.Sprintf("%s (step %q)", b, blocker.Step))
		}
	}
	if len(unfinished) > 0 {
		return fmt.Errorf("cannot start task %s: blocked by %s", id, strings.Join(unfinished, ", "))
	}
	return nil
}

// CheckDelete refuses to delete a task that blocks another one or has left its start step.
func (g *BlockerGraph) CheckDelete(id string) error {
	t, err := g.find(id)
	if err != nil {
		return err
	}
	var blocked []string
	for other, o := range g.Tasks {
		if slices.Contains(o.Blockers, id) {
			blocked = append(blocked, other)
		}
	}
	if len(blocked) > 0 {
		slices.Sort(blocked)
		return fmt.Errorf("cannot delete task %s: blocks %s", id, strings.Join(blocked, ", "))
	}
	if t.leftStartStep() {
		return fmt.Errorf("task %s has left the step it was created at: it ends by the events of its workflow", id)
	}
	return nil
}
