// Package workflow executes JavaScript workflows written against the embedded LGTM SDK on cliche,
// builds and validates their graphs, draws Mermaid diagrams, computes step briefs, evaluates transitions,
// runs the commands of an entered step, and walks workflows without agents.
package workflow

import (
	"errors"
	"fmt"
)

// SDKVersion is the version of the embedded LGTM workflow SDK supported by this binary.
const SDKVersion = 2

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

// StepKind classifies a node in a workflow Graph.
type StepKind string

const (
	KindAgent    StepKind = "agent"
	KindGate     StepKind = "gate"
	KindWorkflow StepKind = "workflow"
	KindExit     StepKind = "exit"
)

// TransitionKey identifies a single declared transition on a step by its source step and declaration index.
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

// SlotSpec is one seat of a role at an agent step.
type SlotSpec struct {
	Slot     string        `json:"slot" yaml:"slot"`
	Role     string        `json:"role" yaml:"role"`
	Outcomes []OutcomeSpec `json:"outcomes" yaml:"outcomes"`
}

// StepSpec is one step, nested workflow, or exit in a workflow Graph.
type StepSpec struct {
	Name   string   `json:"name" yaml:"name"`
	Parent string   `json:"parent,omitempty" yaml:"parent,omitempty"`
	Kind   StepKind `json:"kind" yaml:"kind"`
	// StartStep is the step a nested workflow starts at, as its setStartStep names it.
	StartStep string        `json:"startStep,omitempty" yaml:"start-step,omitempty"`
	Slots     []SlotSpec    `json:"slots,omitempty" yaml:"slots,omitempty"`
	Outcomes  []OutcomeSpec `json:"outcomes,omitempty" yaml:"outcomes,omitempty"`
	Place     string        `json:"place,omitempty" yaml:"-"`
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

// Graph is the static structure of a compiled workflow.
type Graph struct {
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// StartStep is the agent step or gate a new task enters, resolved through nested workflows.
	StartStep string `json:"startStep" yaml:"start-step"`
	// TopStart is the step the top-level workflow's setStartStep names.
	TopStart    string                      `json:"topStart,omitempty" yaml:"-"`
	Order       []string                    `json:"order,omitempty" yaml:"order,omitempty"`
	Steps       map[string]StepSpec         `json:"steps" yaml:"steps"`
	Transitions map[string][]TransitionSpec `json:"transitions,omitempty" yaml:"transitions,omitempty"`
	HasWorktree bool                        `json:"hasWorktree,omitempty" yaml:"has-worktree,omitempty"`
}

// Step returns the step, nested workflow, or exit named name.
func (g *Graph) Step(name string) (StepSpec, bool) {
	if g == nil {
		return StepSpec{}, false
	}
	st, ok := g.Steps[name]
	return st, ok
}

// IsReroutedExit reports whether name is the top-level rerouted exit of g.
func (g *Graph) IsReroutedExit(name string) bool {
	if name != ReroutedOutcome {
		return false
	}
	st, ok := g.Step(name)
	return ok && st.Kind == KindExit && st.Parent == ""
}

// InWorkflow reports whether step is inside the nested workflow wf (walking parent links).
func (g *Graph) InWorkflow(step, wf string) bool {
	if g == nil || wf == "" {
		return false
	}
	for cur := step; cur != ""; {
		if cur == wf {
			return true
		}
		st, ok := g.Steps[cur]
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

// BriefItem is one ordered entry of a Brief: text, file, skill, attachment, launch-instruction, or command (the path
// of a command's output, added when the step is entered).
type BriefItem struct {
	Kind  string `json:"kind" yaml:"kind"`
	Value string `json:"value" yaml:"value"`
}

// Command is a program and its arguments a step runs when the task enters it.
type Command struct {
	Program string   `json:"program" yaml:"program"`
	Args    []string `json:"args,omitempty" yaml:"args,omitempty"`
}

// Brief is the evaluated instruction block for a slot, a gate, or a helper.
type Brief struct {
	Kind             string        `json:"kind" yaml:"kind"`
	Slot             string        `json:"slot,omitempty" yaml:"slot,omitempty"`
	Role             string        `json:"role,omitempty" yaml:"role,omitempty"`
	Soul             string        `json:"soul,omitempty" yaml:"soul,omitempty"`
	ResumeRole       string        `json:"resumeRole,omitempty" yaml:"resume-role,omitempty"`
	ResumeInWorkflow bool          `json:"resumeInWorkflow,omitempty" yaml:"resume-in-workflow,omitempty"`
	Interactive      bool          `json:"interactive,omitempty" yaml:"interactive,omitempty"`
	DynamicSkipped   bool          `json:"dynamicSkipped,omitempty" yaml:"-"`
	DynamicError     string        `json:"dynamicError,omitempty" yaml:"-"`
	Outcomes         []OutcomeSpec `json:"outcomes,omitempty" yaml:"outcomes,omitempty"`
	Items            []BriefItem   `json:"items,omitempty" yaml:"items,omitempty"`
	Commands         []Command     `json:"commands,omitempty" yaml:"commands,omitempty"`
	Helpers          []Brief       `json:"helpers,omitempty" yaml:"helpers,omitempty"`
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
	Answers    map[string][]string
	AllAnswers []string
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

// CommandLog is the output of one command a step ran: what the agents of the step receive as a file.
type CommandLog struct {
	Program  string   `json:"program" yaml:"program"`
	Args     []string `json:"args,omitempty" yaml:"args,omitempty"`
	Cwd      string   `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	ExitCode int      `json:"exitCode" yaml:"exit-code"`
	Stdout   string   `json:"stdout" yaml:"stdout"`
	Stderr   string   `json:"stderr" yaml:"stderr"`
}
