// Package workflow executes JavaScript workflows written against the embedded LGTM SDK on cliche,
// builds and validates their state machine graphs, draws Mermaid diagrams, computes step briefs,
// evaluates transitions, runs code steps and tool checks, and walks workflows without agents.
package workflow

import (
	"errors"
	"fmt"
)

// SDKVersion is the version of the embedded LGTM workflow SDK supported by this binary.
const SDKVersion = 1

// ReroutedOutcome is the reserved outcome and exit name for switching a task to another workflow.
const ReroutedOutcome = "rerouted"

// CheckSDKVersion refuses legacy YAML tasks (version 0) and tasks created with an unsupported SDK version.
func CheckSDKVersion(v int) error {
	if v == 0 {
		return errors.New("task was created under a YAML pipeline and cannot continue")
	}
	if v != SDKVersion {
		return fmt.Errorf("task uses workflow SDK v%d; this lgtm supports SDK v%d", v, SDKVersion)
	}
	return nil
}

// StateKind classifies a node in a workflow Graph.
type StateKind string

const (
	KindAgent   StateKind = "agent"
	KindOwner   StateKind = "owner"
	KindCode    StateKind = "code"
	KindMachine StateKind = "machine"
	KindExit    StateKind = "exit"
)

// TransitionKey identifies a single declared transition on a state by its source state and declaration index.
type TransitionKey struct {
	From string
	Idx  int
}

// OutcomeSpec is a declared outcome with its human-readable meaning.
type OutcomeSpec struct {
	Name    string `json:"name" yaml:"name"`
	Meaning string `json:"meaning" yaml:"meaning"`
	Place   string `json:"place,omitempty" yaml:"-"`
}

// AssignmentSpec is one seated role slot at an agent step.
type AssignmentSpec struct {
	Slot     string        `json:"slot" yaml:"slot"`
	Role     string        `json:"role" yaml:"role"`
	Outcomes []OutcomeSpec `json:"outcomes" yaml:"outcomes"`
}

// StateSpec is one state, nested machine, or exit in a workflow Graph.
type StateSpec struct {
	Name        string           `json:"name" yaml:"name"`
	Parent      string           `json:"parent,omitempty" yaml:"parent,omitempty"`
	Kind        StateKind        `json:"kind" yaml:"kind"`
	Initial     string           `json:"initial,omitempty" yaml:"initial,omitempty"`
	Assignments []AssignmentSpec `json:"assignments,omitempty" yaml:"assignments,omitempty"`
	Outcomes    []OutcomeSpec    `json:"outcomes,omitempty" yaml:"outcomes,omitempty"`
	Place       string           `json:"place,omitempty" yaml:"-"`
}

// TransitionSpec is one declared outgoing transition from From at index Idx.
type TransitionSpec struct {
	From         string `json:"from" yaml:"from"`
	Idx          int    `json:"idx" yaml:"idx"`
	To           string `json:"to" yaml:"to"`
	Outcome      string `json:"outcome,omitempty" yaml:"outcome,omitempty"`
	Label        string `json:"label,omitempty" yaml:"label,omitempty"`
	LimitMax     int    `json:"limitMax,omitempty" yaml:"limit-max,omitempty"`
	HasPredicate bool   `json:"hasPredicate,omitempty" yaml:"has-predicate,omitempty"`
	Place        string `json:"place,omitempty" yaml:"-"`
}

// CheckSpec is a preflight tool check declared with StateMachine.addCheck.
type CheckSpec struct {
	Name    string   `json:"name" yaml:"name"`
	Program string   `json:"program" yaml:"program"`
	Args    []string `json:"args,omitempty" yaml:"args,omitempty"`
}

// Graph is the static structure of a compiled workflow.
type Graph struct {
	Name        string                      `json:"name,omitempty" yaml:"name,omitempty"`
	StartState  string                      `json:"startState" yaml:"start-state"`
	TopInitial  string                      `json:"topInitial,omitempty" yaml:"-"`
	Order       []string                    `json:"order,omitempty" yaml:"order,omitempty"`
	States      map[string]StateSpec        `json:"states" yaml:"states"`
	Transitions map[string][]TransitionSpec `json:"transitions,omitempty" yaml:"transitions,omitempty"`
	Checks      []CheckSpec                 `json:"checks,omitempty" yaml:"checks,omitempty"`
	HasWorktree bool                        `json:"hasWorktree,omitempty" yaml:"has-worktree,omitempty"`
}

func (g *Graph) State(name string) (StateSpec, bool) {
	if g == nil {
		return StateSpec{}, false
	}
	st, ok := g.States[name]
	return st, ok
}

// IsReroutedExit reports whether name is the top-level rerouted exit of g.
func (g *Graph) IsReroutedExit(name string) bool {
	if name != ReroutedOutcome {
		return false
	}
	st, ok := g.State(name)
	return ok && st.Kind == KindExit && st.Parent == ""
}

// InMachine reports whether step is inside machine (walking parent links).
func (g *Graph) InMachine(step, machine string) bool {
	if g == nil || machine == "" {
		return false
	}
	for cur := step; cur != ""; {
		if cur == machine {
			return true
		}
		st, ok := g.States[cur]
		if !ok {
			return false
		}
		cur = st.Parent
	}
	return false
}

// Snapshot is a frozen, self-contained copy of a workflow's loaded modules and built Graph.
type Snapshot struct {
	Name        string
	EntryFile   string
	EntryKey    string
	Description string
	SDKVersion  int
	Digest      string
	Modules     map[string]string
	Graph       Graph
}

type Discovered struct {
	Name        string `yaml:"name"`
	Source      string `yaml:"source"`
	File        string `yaml:"file,omitempty"`
	Dir         string `yaml:"-"`
	Description string `yaml:"description"`
}

// BriefItem is one ordered entry (read, say, skill, attach) of a Brief.
type BriefItem struct {
	Kind  string `json:"kind" yaml:"kind"`
	Value string `json:"value" yaml:"value"`
}

// Brief is the evaluated instruction block for an assignment, owner step, or helper.
type Brief struct {
	Kind            string        `json:"kind" yaml:"kind"`
	Slot            string        `json:"slot,omitempty" yaml:"slot,omitempty"`
	Role            string        `json:"role,omitempty" yaml:"role,omitempty"`
	Soul            string        `json:"soul,omitempty" yaml:"soul,omitempty"`
	Command         string        `json:"command,omitempty" yaml:"command,omitempty"`
	Keep            bool          `json:"keep,omitempty" yaml:"keep,omitempty"`
	ContinueRole    string        `json:"continueRole,omitempty" yaml:"continue-role,omitempty"`
	ContinueInGroup bool          `json:"continueInGroup,omitempty" yaml:"continue-in-group,omitempty"`
	ContinuesPath   string        `json:"continuesPath,omitempty" yaml:"continues-path,omitempty"`
	Interactive     bool          `json:"interactive,omitempty" yaml:"interactive,omitempty"`
	DynamicSkipped  bool          `json:"dynamicSkipped,omitempty" yaml:"-"`
	DynamicError    string        `json:"dynamicError,omitempty" yaml:"-"`
	Outcomes        []OutcomeSpec `json:"outcomes,omitempty" yaml:"outcomes,omitempty"`
	Items           []BriefItem   `json:"items,omitempty" yaml:"items,omitempty"`
	Helpers         []Brief       `json:"helpers,omitempty" yaml:"helpers,omitempty"`
}

// Edge is one concrete transition taken during Evaluate.
type Edge struct {
	From          string `json:"from" yaml:"from"`
	TransitionIdx int    `json:"transitionIdx" yaml:"transition-idx"`
	To            string `json:"to" yaml:"to"`
}

// HistoryReport is a launch attempt exposed on TaskContext.History.
type HistoryReport struct {
	Seq        int    `json:"seq"`
	Slot       string `json:"slot"`
	Attempt    int    `json:"attempt"`
	Role       string `json:"role"`
	Model      string `json:"model,omitempty"`
	BriefPath  string `json:"brief,omitempty"`
	AnswerPath string `json:"answer,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Reroute    string `json:"reroute,omitempty"`
	Superseded bool   `json:"superseded,omitempty"`
}

// HistoryEntry is one ended visit exposed on TaskContext.History.
type HistoryEntry struct {
	Step    string          `json:"step"`
	Round   int             `json:"round"`
	Outcome string          `json:"outcome"`
	Entered string          `json:"entered"`
	Left    string          `json:"left"`
	Edges   []Edge          `json:"edges,omitempty"`
	Reports []HistoryReport `json:"reports,omitempty"`
}

// TaskContext is the runtime view of a task bridged to JS callbacks.
type TaskContext struct {
	ID         string
	Workflow   string
	Reason     string
	Step       string
	Round      int
	Repo       string
	RunDir     string
	Worktree   string
	TaskFile   string
	History    []HistoryEntry
	Data       map[string]string
	Answers    map[string][]string
	AllAnswers []string
	LastBrief  func(role string, inGroup bool) string
}

// LaunchOutcome is one launch's reported outcome passed to Evaluate.
type LaunchOutcome struct {
	Slot    string `json:"slot"`
	Role    string `json:"role"`
	Model   string `json:"model"`
	Outcome string `json:"outcome"`
	Answer  string `json:"answer"`
	Reroute string `json:"reroute"`
}

// EvalResult is the outcome of evaluating transitions out of a step.
type EvalResult struct {
	Next    string `json:"next"`
	Outcome string `json:"outcome"`
	Reroute string `json:"reroute"`
	Edges   []Edge `json:"edges"`
}

// CommandLog records one program execution made by a code step or check.
type CommandLog struct {
	Program  string   `json:"program" yaml:"program"`
	Args     []string `json:"args,omitempty" yaml:"args,omitempty"`
	Cwd      string   `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Stdout   string   `json:"stdout,omitempty" yaml:"stdout,omitempty"`
	Stderr   string   `json:"stderr,omitempty" yaml:"stderr,omitempty"`
	ExitCode int      `json:"exitCode" yaml:"exit-code"`
}

type CodeResult struct {
	Outcome  string            `json:"outcome"`
	Reroute  string            `json:"reroute,omitempty"`
	Data     map[string]string `json:"data,omitempty"`
	Commands []CommandLog      `json:"commands,omitempty"`
}
