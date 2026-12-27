package pipeline

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/workflow"
)

// Start puts t on the start step of its workflow. The commands it returns run once the task is stored.
func (e Env) Start(ctx context.Context, t *Task, now time.Time) (StepCommands, error) {
	return e.enter(ctx, t, e.Snap.Graph.StartStep, now)
}

// Advance takes t over the transition its workflow picks for the reports of the step or for d, or starts it once its
// blockers have ended. The commands it returns run once the task is stored.
func (e Env) Advance(ctx context.Context, t *Task, d Decision, blockers *BlockerGraph, now time.Time) (StepCommands, error) {
	g := &e.Snap.Graph
	st, _ := g.Step(t.Step)
	models := map[string][]string{}
	for _, s := range st.Slots {
		live, err := e.models(t.Workflow, st.Name, s.Slot, s.Role)
		if err != nil {
			return StepCommands{}, err
		}
		models[s.Slot] = modelNames(live)
	}
	outcomes, err := t.StepOutcomes(g, d, models)
	if err != nil {
		return StepCommands{}, fmt.Errorf("cannot advance task %s: %w", e.ID, err)
	}
	if !t.Started() {
		if err := blockers.CheckStart(e.ID); err != nil {
			return StepCommands{}, err
		}
		return e.Start(ctx, t, now)
	}
	ev, err := e.leave(ctx, t, outcomes, now)
	if err != nil {
		return StepCommands{}, fmt.Errorf("task %s: %w", e.ID, err)
	}
	if ev.Reroute != "" {
		if err := e.checkRerouteTarget(ctx, ev.Reroute); err != nil {
			return StepCommands{}, err
		}
	}
	return e.enter(ctx, t, ev.Next, now)
}

const movedOutcome = "moved"

type Move struct {
	To, Reason string
	// Confirm is the code that the refusal of the same move without it names.
	Confirm string
}

// Move puts t on step m.To past the transitions of its workflow. Loop counts stay as they are: only the owner's
// decision at a gate resets them. The commands it returns run once the task is stored.
func (e Env) Move(ctx context.Context, t *Task, m Move, now time.Time) (StepCommands, error) {
	if err := e.checkMove(t, m); err != nil {
		return StepCommands{}, fmt.Errorf("cannot move task %s: %w", e.ID, err)
	}
	v := t.CurrentVisit()
	v.Left, v.Outcome, v.MoveReason = now, movedOutcome, m.Reason
	return e.enter(ctx, t, m.To, now)
}

func (e Env) checkMove(t *Task, m Move) error {
	if strings.TrimSpace(m.Reason) == "" {
		return errors.New("it needs a reason")
	}
	if !t.Started() {
		return fmt.Errorf("it has not started; lgtm task advance %s starts it once its blockers have ended", e.ID)
	}
	if t.CurrentVisit() == nil {
		return fmt.Errorf("it has ended at %q; create a new task with lgtm task create", t.Step)
	}
	g := &e.Snap.Graph
	var steps []string
	for _, name := range g.Order {
		st, _ := g.Step(name)
		exit := st.Kind == workflow.KindExit && st.Parent == "" && !g.IsReroutedExit(name)
		if exit || st.Kind == workflow.KindAgent || st.Kind == workflow.KindGate {
			steps = append(steps, name)
		}
	}
	if !slices.Contains(steps, m.To) {
		return fmt.Errorf("no step %q to stand at; steps: %s", m.To, strings.Join(steps, ", "))
	}
	// The code holds for this visit and this target only, so a confirmation cannot be typed out of habit or used twice.
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%s", e.ID, len(t.Visits), m.To))
	if code := fmt.Sprintf("%x", sum[:3]); m.Confirm != code {
		return fmt.Errorf(`nothing has changed yet, confirm the move first.
lgtm task move is not the way a task goes on: that is lgtm task advance %[1]s. A move skips the transitions, the loop limits and the gates of the workflow, and is only for a task that stands on the wrong step.
The task stands at %[2]q round %[3]d and would go to %[4]q.
If the task is only waiting for reports or for the owner's decision, get them and run lgtm task advance %[1]s.
If you are sure that it has to be moved by hand, run the same command again with --confirm %[5]s`, e.ID, t.Step, t.Round, m.To, code)
	}
	return nil
}

func (e Env) leave(ctx context.Context, t *Task, outcomes []workflow.LaunchOutcome, now time.Time) (*workflow.EvalResult, error) {
	g := &e.Snap.Graph
	v := t.CurrentVisit()
	ev, err := e.Snap.Evaluate(ctx, v.Step, e.context(t, v.Worktree), outcomes, t.Taken(g))
	if err != nil {
		return nil, err
	}
	if g.IsReroutedExit(ev.Next) {
		if strings.TrimSpace(ev.Reroute) == "" {
			return nil, errors.New("rerouted exit reached without a target workflow")
		}
		t.RerouteWorkflow = ev.Reroute
	}
	v.Left, v.Outcome, v.Edges = now, ev.Outcome, ev.Edges
	return ev, nil
}

func (e Env) enter(ctx context.Context, t *Task, step string, now time.Time) (StepCommands, error) {
	briefs, err := e.arrive(ctx, t, step, now)
	if err != nil {
		return StepCommands{}, err
	}
	if _, err := e.Launches(t); err != nil {
		return StepCommands{}, err
	}
	cmds, err := e.stepCommands(briefs, step, t.Round)
	if err != nil || len(cmds.list) == 0 {
		return cmds, err
	}
	cmds.dir = commandDir(e.Repo, t.CurrentVisit().Worktree)
	for _, c := range cmds.list {
		if err := workflow.CheckProgram(c.Program, cmds.dir, e.Settings.AllowedPrograms); err != nil {
			return StepCommands{}, fmt.Errorf("step %q: %w", step, err)
		}
	}
	return cmds, nil
}

func (e Env) arrive(ctx context.Context, t *Task, step string, now time.Time) ([]workflow.Brief, error) {
	st, ok := e.Snap.Graph.Step(step)
	if !ok {
		return nil, fmt.Errorf("unknown step %q", step)
	}
	t.Step, t.Round = step, 0
	if st.Kind == workflow.KindExit {
		return nil, nil
	}
	t.Round = 1
	for _, v := range t.Visits {
		if v.Step == step {
			t.Round++
		}
	}
	tc := e.context(t, "")
	var err error
	if tc.Worktree, err = e.Snap.Worktree(ctx, e.Repo, tc); err != nil {
		return nil, err
	}
	briefs, err := e.Snap.Enter(ctx, step, tc)
	if err != nil {
		return nil, err
	}
	stored, err := e.visitBriefs(briefs, step, t.Round)
	if err != nil {
		return nil, err
	}
	t.Visits = append(t.Visits, Visit{Step: step, Round: t.Round, Entered: now, Worktree: tc.Worktree, Briefs: stored})
	return briefs, nil
}

func (e Env) visitBriefs(briefs []workflow.Brief, step string, round int) ([]VisitBrief, error) {
	cmds, err := e.stepCommands(briefs, step, round)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for i, c := range cmds.list {
		files[commandKey(c)] = cmds.files[i]
	}
	var out []VisitBrief
	add := func(parent *int, b workflow.Brief) {
		items := slices.Clone(b.Items)
		for _, c := range workflow.DistinctCommands(b.Commands) {
			items = append(items, workflow.BriefItem{Kind: "command", Value: files[commandKey(c)]})
		}
		out = append(out, VisitBrief{
			Seq: len(out), Kind: b.Kind, ParentSeq: parent, Slot: b.Slot, Role: b.Role, Soul: b.Soul,
			ResumeRole: b.ResumeRole, ResumeInWorkflow: b.ResumeInWorkflow, Interactive: b.Interactive, Items: items,
		})
	}
	for _, b := range briefs {
		parent := len(out)
		add(nil, b)
		for _, h := range b.Helpers {
			add(&parent, h)
		}
	}
	return out, nil
}

func (e Env) stepCommands(briefs []workflow.Brief, step string, round int) (StepCommands, error) {
	var all []workflow.Command
	for _, b := range briefs {
		all = append(all, b.Commands...)
		for _, h := range b.Helpers {
			all = append(all, h.Commands...)
		}
	}
	cmds := StepCommands{list: workflow.DistinctCommands(all)}
	for i := range cmds.list {
		file, err := rundir.Command(e.root(), e.ID, step, round, i+1)
		if err != nil {
			return StepCommands{}, err
		}
		cmds.files = append(cmds.files, file)
	}
	return cmds, nil
}

func commandKey(c workflow.Command) string {
	return strings.Join(append([]string{c.Program}, c.Args...), "\x00")
}

func commandDir(repo, worktree string) string {
	if info, err := os.Stat(worktree); worktree != "" && err == nil && info.IsDir() {
		return worktree
	}
	return repo
}

// StepCommands are the commands of a step the task has entered, each with the file for its output.
type StepCommands struct {
	dir   string
	list  []workflow.Command
	files []string
}

// Prepare names every command in the file for its output, so that UnfinishedCommands knows them until Run ends.
func (c StepCommands) Prepare() error {
	for i, cmd := range c.list {
		data, err := yaml.Marshal(workflow.CommandLog{
			Program: cmd.Program, Args: cmd.Args, Cwd: c.dir, ExitCode: -1,
			Error: fmt.Sprintf("lgtm process %d has not finished the command", os.Getpid()),
		})
		if err != nil {
			return err
		}
		if err := rundir.CreateCommand(c.files[i], data); err != nil {
			return err
		}
	}
	return nil
}

// Run runs the prepared commands one after another and writes their outputs. A command that could not run does not
// stop the next one: UnfinishedCommands of the visit names it.
func (c StepCommands) Run(ctx context.Context) error {
	for i, cmd := range c.list {
		data, err := yaml.Marshal(workflow.RunCommand(ctx, cmd, c.dir))
		if err != nil {
			return err
		}
		if err := rundir.FillCommand(c.files[i], data); err != nil {
			return err
		}
	}
	return nil
}

// UnfinishedCommand is a command of a step that has given no result.
type UnfinishedCommand struct {
	File    string   `yaml:"file"`
	Program string   `yaml:"program,omitempty"`
	Args    []string `yaml:"args,omitempty"`
	Cwd     string   `yaml:"cwd,omitempty"`
	Error   string   `yaml:"error"`
}

// UnfinishedCommands reads the output files of the step t stands at. A file
// that does not name a program is an output written by hand, whatever it holds.
func (t *Task) UnfinishedCommands() []UnfinishedCommand {
	v := t.CurrentVisit()
	if v == nil {
		return nil
	}
	var out []UnfinishedCommand
	seen := map[string]bool{}
	for _, b := range v.Briefs {
		for _, it := range b.Items {
			if it.Kind != "command" || seen[it.Value] {
				continue
			}
			seen[it.Value] = true
			data, err := os.ReadFile(it.Value)
			if err != nil {
				out = append(out, UnfinishedCommand{File: it.Value, Error: err.Error()})
				continue
			}
			var u UnfinishedCommand
			_ = yaml.Unmarshal(data, &u)
			if u.Program != "" && u.Error != "" {
				u.File = it.Value
				out = append(out, u)
			}
		}
	}
	return out
}
