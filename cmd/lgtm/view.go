package main

import (
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/syntax"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/usage"
	"github.com/hakastein/lgtm/internal/workflow"
)

type rerouteInfo struct {
	Workflow string              `yaml:"workflow"`
	Answers  map[string][]string `yaml:"answers,omitempty"`
	TaskFile string              `yaml:"task-file,omitempty"`
}

type taskOutcomeView struct {
	Name    string `yaml:"name"`
	Meaning string `yaml:"meaning"`
}

type instructionView struct {
	Text string `yaml:"text,omitempty"`
	File string `yaml:"file,omitempty"`
}

type taskHelperView struct {
	Slot               string            `yaml:"slot"`
	Role               string            `yaml:"role"`
	Model              string            `yaml:"model,omitempty"`
	Effort             string            `yaml:"effort,omitempty"`
	Harness            string            `yaml:"harness,omitempty"`
	Soul               string            `yaml:"soul,omitempty"`
	Instructions       []instructionView `yaml:"instructions,omitempty"`
	Skills             []string          `yaml:"skills,omitempty"`
	Attachments        []string          `yaml:"attachments,omitempty"`
	Commands           []string          `yaml:"commands,omitempty"`
	LaunchInstructions []string          `yaml:"launch-instructions,omitempty"`
	Brief              string            `yaml:"brief"`
	Held               string            `yaml:"held,omitempty"`
}

type taskLaunchView struct {
	Slot               string            `yaml:"slot"`
	Role               string            `yaml:"role"`
	Model              string            `yaml:"model,omitempty"`
	Effort             string            `yaml:"effort,omitempty"`
	Harness            string            `yaml:"harness,omitempty"`
	Soul               string            `yaml:"soul,omitempty"`
	Instructions       []instructionView `yaml:"instructions,omitempty"`
	Skills             []string          `yaml:"skills,omitempty"`
	Attachments        []string          `yaml:"attachments,omitempty"`
	Commands           []string          `yaml:"commands,omitempty"`
	LaunchInstructions []string          `yaml:"launch-instructions,omitempty"`
	Resume             string            `yaml:"resume,omitempty"`
	Interactive        bool              `yaml:"interactive,omitempty"`
	Outcomes           []taskOutcomeView `yaml:"outcomes,omitempty"`
	Brief              string            `yaml:"brief"`
	Answer             string            `yaml:"answer,omitempty"`
	Report             string            `yaml:"report,omitempty"`
	Attempt            int               `yaml:"attempt"`
	Status             string            `yaml:"status"`
	Outcome            string            `yaml:"outcome,omitempty"`
	Reason             string            `yaml:"reason,omitempty"`
	Held               string            `yaml:"held,omitempty"`
	Helpers            []taskHelperView  `yaml:"helpers,omitempty"`
}

type blockerView struct {
	Task  string `yaml:"task"`
	Step  string `yaml:"step,omitempty"`
	Ended bool   `yaml:"ended"`
}

type taskView struct {
	Task           string            `yaml:"task"`
	Workflow       string            `yaml:"workflow"`
	WorkflowFile   string            `yaml:"workflow-file,omitempty"`
	WorkflowDigest string            `yaml:"workflow-digest,omitempty"`
	SDKVersion     int               `yaml:"sdk-version,omitempty"`
	Reason         string            `yaml:"reason,omitempty"`
	Step           string            `yaml:"step,omitempty"`
	Round          int               `yaml:"round,omitempty"`
	Kind           string            `yaml:"kind,omitempty"`
	BlockedBy      []blockerView     `yaml:"blocked-by,omitempty"`
	Soul           string            `yaml:"soul,omitempty"`
	Worktree       string            `yaml:"worktree,omitempty"`
	TaskFile       string            `yaml:"task-file,omitempty"`
	Instructions   []instructionView `yaml:"instructions,omitempty"`
	Attachments    []string          `yaml:"attachments,omitempty"`
	Commands       []string          `yaml:"commands,omitempty"`
	// UnfinishedCommands are the commands of the step that gave no result: they run now, or could not start.
	UnfinishedCommands []pipeline.UnfinishedCommand `yaml:"unfinished-commands,omitempty"`
	Answers            map[string][]string          `yaml:"answers,omitempty"`
	Launches           []taskLaunchView             `yaml:"launches,omitempty"`
	Outcomes           []taskOutcomeView            `yaml:"outcomes,omitempty"`
	Reroute            *rerouteInfo                 `yaml:"reroute,omitempty"`
	RanOut             []string                     `yaml:"ran-out,omitempty"`
	Loops              []string                     `yaml:"loops,omitempty"`
	Limits             []string                     `yaml:"limits,omitempty"`
	History            []historyLine                `yaml:"history,omitempty"`
}

type historyLine struct {
	Step    string `yaml:"step"`
	Round   int    `yaml:"round"`
	Outcome string `yaml:"outcome"`
	To      string `yaml:"to,omitempty"`
	Reason  string `yaml:"reason,omitempty"`
}

func (h historyLine) MarshalYAML() (any, error) {
	type plain historyLine
	var n yaml.Node
	if err := n.Encode(plain(h)); err != nil {
		return nil, err
	}
	n.Style = yaml.FlowStyle
	return &n, nil
}

func blockerViews(g *pipeline.BlockerGraph, id string) []blockerView {
	var out []blockerView
	for _, b := range g.Tasks[id].Blockers {
		out = append(out, blockerView{Task: b, Step: g.Tasks[b].Step, Ended: g.Tasks[b].Ended()})
	}
	return out
}

func (r *run) env() pipeline.Env {
	return pipeline.Env{ID: r.taskID, Repo: r.main, Snap: r.snap, Settings: r.settings}
}

func (r *run) view(task *pipeline.Task, blockers *pipeline.BlockerGraph) (taskView, error) {
	readings, err := usage.Readings(r.db, r.settings)
	if err != nil {
		return taskView{}, err
	}
	taskFile, err := rundir.TaskFile(rundir.Root(r.main), r.taskID)
	if err != nil {
		return taskView{}, err
	}
	view := taskView{
		Task:           r.taskID,
		Workflow:       task.Workflow,
		WorkflowFile:   task.WorkflowFile,
		WorkflowDigest: task.WorkflowDigest,
		SDKVersion:     task.SDKVersion,
		Reason:         task.Reason,
		Step:           task.Step,
		Round:          task.Round,
		BlockedBy:      blockerViews(blockers, r.taskID),
		TaskFile:       taskFile,
	}
	if r.settings.Soul != "" {
		view.Soul, _ = r.settings.File(r.main, r.settings.Soul)
	}
	for _, reading := range usage.Spent(readings, r.settings) {
		view.Limits = append(view.Limits, reading.String())
	}
	if !task.Started() {
		view.Kind = "blocked"
		return view, nil
	}

	g := &r.snap.Graph
	st, _ := g.Step(task.Step)
	view.Kind = string(st.Kind)
	view.Answers = task.AnswersByStep()
	view.History = historyLines(task)
	view.RanOut = task.RanOut(g)
	view.Loops = task.Loops(g)
	view.UnfinishedCommands = task.UnfinishedCommands()
	if v := task.CurrentVisit(); v != nil {
		view.Worktree = v.Worktree
		for _, b := range v.Briefs {
			if b.Kind == "gate" {
				items := r.briefItems(b)
				view.Instructions, view.Attachments, view.Commands = items.instructions, items.attachments, items.commands
			}
		}
	}
	view.Outcomes = outcomeViews(st.Outcomes)
	if g.IsReroutedExit(task.Step) {
		view.Reroute = &rerouteInfo{Workflow: task.RerouteWorkflow, Answers: view.Answers, TaskFile: taskFile}
	}
	launches, err := r.env().Launches(task)
	if err != nil {
		return taskView{}, err
	}
	for _, l := range launches {
		lv, err := r.launchView(task, l, readings)
		if err != nil {
			return taskView{}, err
		}
		view.Launches = append(view.Launches, lv)
	}
	return view, nil
}

func historyLines(task *pipeline.Task) []historyLine {
	var out []historyLine
	for i, v := range task.Visits {
		if v.Outcome == "" {
			continue
		}
		line := historyLine{Step: v.Step, Round: v.Round, Outcome: v.Outcome, Reason: v.MoveReason}
		if v.Moved() {
			line.To = task.Step
			if i+1 < len(task.Visits) {
				line.To = task.Visits[i+1].Step
			}
		}
		out = append(out, line)
	}
	return out
}

func outcomeViews(outcomes []workflow.OutcomeSpec) []taskOutcomeView {
	var out []taskOutcomeView
	for _, o := range outcomes {
		out = append(out, taskOutcomeView{Name: o.Name, Meaning: o.Meaning})
	}
	return out
}

func (r *run) launchView(task *pipeline.Task, l pipeline.Launch, readings []usage.Reading) (taskLaunchView, error) {
	report, err := reportCommand(r.taskID, l.Brief.Slot, l.FileModel)
	if err != nil {
		return taskLaunchView{}, err
	}
	items, harness := r.briefItems(l.Brief), r.harness(task, l.Brief)
	view := taskLaunchView{
		Slot:               l.Brief.Slot,
		Role:               l.Brief.Role,
		Model:              l.Model.Name,
		Effort:             l.Model.Effort,
		Harness:            harness,
		Soul:               items.soul,
		Instructions:       items.instructions,
		Skills:             items.skills,
		Attachments:        items.attachments,
		Commands:           items.commands,
		LaunchInstructions: items.launchInstructions,
		Resume:             l.Resume,
		Interactive:        l.Brief.Interactive,
		Outcomes:           outcomeViews(l.Outcomes),
		Brief:              l.BriefPath,
		Answer:             l.AnswerPath,
		Report:             report,
		Attempt:            l.Attempt,
		Status:             "pending",
		Held:               usage.Held(readings, harness, l.Model.Name),
	}
	if l.Reported() {
		view.Status, view.Outcome, view.Reason = "reported", l.Report.Outcome, l.Report.Reason
	}
	for _, h := range l.Helpers {
		items, harness := r.briefItems(h.Brief), r.harness(task, h.Brief)
		view.Helpers = append(view.Helpers, taskHelperView{
			Slot:               h.Brief.Slot,
			Role:               h.Brief.Role,
			Model:              h.Model.Name,
			Effort:             h.Model.Effort,
			Harness:            harness,
			Soul:               items.soul,
			Instructions:       items.instructions,
			Skills:             items.skills,
			Attachments:        items.attachments,
			Commands:           items.commands,
			LaunchInstructions: items.launchInstructions,
			Brief:              h.BriefPath,
			Held:               usage.Held(readings, harness, h.Model.Name),
		})
	}
	return view, nil
}

func (r *run) harness(task *pipeline.Task, b pipeline.VisitBrief) string {
	if h := r.settings.ResolveHarness(task.Workflow, task.Step, b.Slot, b.Role); h != "" {
		return h
	}
	orchestrator, _ := usage.Caller()
	return orchestrator
}

type briefItems struct {
	soul               string
	instructions       []instructionView
	skills             []string
	attachments        []string
	commands           []string
	launchInstructions []string
}

func (r *run) briefItems(b pipeline.VisitBrief) briefItems {
	var out briefItems
	if b.Soul != "" {
		out.soul, _ = r.settings.File(r.main, b.Soul)
	}
	for _, it := range b.Items {
		switch it.Kind {
		case "text":
			out.instructions = append(out.instructions, instructionView{Text: it.Value})
		case "file":
			p, _ := r.settings.File(r.main, it.Value)
			out.instructions = append(out.instructions, instructionView{File: p})
		case "skill":
			out.skills = append(out.skills, it.Value)
		case "attachment":
			out.attachments = append(out.attachments, it.Value)
		case "command":
			out.commands = append(out.commands, it.Value)
		case "launch-instruction":
			out.launchInstructions = append(out.launchInstructions, it.Value)
		}
	}
	return out
}

func reportCommand(id, slot, nameModel string) (string, error) {
	args := []string{"lgtm", "task", "report", id, slot, "<outcome>", "--file", "<path>"}
	if nameModel != "" {
		args = append(args, "--model", nameModel)
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		if arg == "<outcome>" || arg == "<path>" {
			quoted[i] = arg
			continue
		}
		q, err := syntax.Quote(arg, syntax.LangPOSIX)
		if err != nil {
			return "", err
		}
		quoted[i] = q
	}
	return strings.Join(quoted, " "), nil
}

func encodeYAML(w io.Writer, v any) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	return enc.Encode(v)
}
