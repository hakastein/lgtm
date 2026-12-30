package main

import (
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/syntax"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/report"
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
	History            flowRows[historyLine]        `yaml:"history,omitempty"`
}

type historyLine struct {
	Step    string `yaml:"step"`
	Round   int    `yaml:"round"`
	Outcome string `yaml:"outcome"`
	To      string `yaml:"to,omitempty"`
	Reason  string `yaml:"reason,omitempty"`
}

// flowRows prints a list with one flow-style row per line.
type flowRows[T any] []T

func (rows flowRows[T]) MarshalYAML() (any, error) {
	var n yaml.Node
	if err := n.Encode([]T(rows)); err != nil {
		return nil, err
	}
	for _, row := range n.Content {
		row.Style = yaml.FlowStyle
	}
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
	for _, reading := range readings {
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
		Held:               usage.Held(readings, harness),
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
			Held:               usage.Held(readings, harness),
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

// totalsView has no MarshalYAML: a view that embeds it would inherit the method and print only the totals.
type totalsView struct {
	Sessions int           `yaml:"sessions"`
	Unread   int           `yaml:"unread,omitempty"`
	Unpriced int           `yaml:"unpriced,omitempty"`
	Cost     float64       `yaml:"cost"`
	Active   time.Duration `yaml:"active"`
}

type tokensView struct {
	Input      int64 `yaml:"input"`
	Output     int64 `yaml:"output"`
	CacheRead  int64 `yaml:"cache-read"`
	CacheWrite int64 `yaml:"cache-write"`
}

type runSummaryView struct {
	Repo         string    `yaml:"repo"`
	Started      time.Time `yaml:"started,omitempty"`
	totalsView   `yaml:",inline"`
	OwnerWait    time.Duration            `yaml:"owner-wait"`
	Tokens       tokensView               `yaml:"tokens,flow"`
	Unrecorded   []string                 `yaml:"unrecorded,omitempty,flow"`
	Orchestrator totalsView               `yaml:"orchestrator,flow"`
	Unbriefed    totalsView               `yaml:"unbriefed,flow"`
	Tasks        flowRows[taskSummaryRow] `yaml:"tasks"`
	Roles        flowRows[roleRow]        `yaml:"roles"`
	Models       flowRows[modelRow]       `yaml:"models"`
	Steps        flowRows[stepRow]        `yaml:"steps"`
}

type taskSummaryRow struct {
	Task       string `yaml:"task"`
	Workflow   string `yaml:"workflow,omitempty"`
	Step       string `yaml:"step,omitempty"`
	totalsView `yaml:",inline"`
	Gate       time.Duration `yaml:"gate"`
}

type taskSummaryView struct {
	taskSummaryRow `yaml:",inline"`
	Tokens         tokensView        `yaml:"tokens,flow"`
	Unrecorded     []string          `yaml:"unrecorded,omitempty,flow"`
	Roles          flowRows[roleRow] `yaml:"roles"`
	Steps          flowRows[stepRow] `yaml:"steps"`
}

type roleRow struct {
	Role     string  `yaml:"role"`
	Sessions int     `yaml:"sessions"`
	Unread   int     `yaml:"unread,omitempty"`
	Unpriced int     `yaml:"unpriced,omitempty"`
	Cost     float64 `yaml:"cost"`
}

type modelRow struct {
	Model    string  `yaml:"model"`
	Requests int     `yaml:"requests"`
	Unpriced int     `yaml:"unpriced,omitempty"`
	Cost     float64 `yaml:"cost"`
}

type stepRow struct {
	Step   string        `yaml:"step"`
	Visits int           `yaml:"visits"`
	Time   time.Duration `yaml:"time"`
}

func newRunSummaryView(r *report.Report) runSummaryView {
	view := runSummaryView{
		Repo:         r.Repo,
		Started:      r.Started.Truncate(time.Second),
		totalsView:   newTotalsView(r.Totals),
		OwnerWait:    wholeSeconds(r.Orchestrator.WaitMs),
		Tokens:       newTokensView(r.Totals.Tokens),
		Unrecorded:   unrecordedKinds(r.Totals.Unrecorded),
		Orchestrator: newTotalsView(r.Orchestrator),
		Unbriefed:    newTotalsView(r.Unbriefed),
		Roles:        roleRows(r.Roles),
		Steps:        stepRows(r.Steps),
	}
	for _, t := range r.Tasks {
		view.Tasks = append(view.Tasks, newTaskSummaryRow(t))
	}
	for _, m := range r.Models {
		view.Models = append(view.Models, modelRow{Model: m.Name, Requests: m.Requests, Unpriced: m.Unpriced, Cost: cents(m.Cost)})
	}
	return view
}

func newTaskSummaryView(t report.TaskSummary) taskSummaryView {
	return taskSummaryView{
		taskSummaryRow: newTaskSummaryRow(t.Task),
		Tokens:         newTokensView(t.Tokens),
		Unrecorded:     unrecordedKinds(t.Unrecorded),
		Roles:          roleRows(t.Roles),
		Steps:          stepRows(t.Steps),
	}
}

func newTaskSummaryRow(t report.Task) taskSummaryRow {
	return taskSummaryRow{Task: t.ID, Workflow: t.Workflow, Step: t.Step, totalsView: newTotalsView(t.Totals), Gate: wholeSeconds(t.OwnerMs)}
}

func newTotalsView(t report.Totals) totalsView {
	return totalsView{Sessions: t.Sessions, Unread: t.Unread, Unpriced: t.Unpriced, Cost: cents(t.Cost), Active: wholeSeconds(t.ActiveMs)}
}

func newTokensView(t report.Tokens) tokensView {
	return tokensView{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite}
}

func roleRows(roles []report.Group) flowRows[roleRow] {
	var out flowRows[roleRow]
	for _, g := range roles {
		out = append(out, roleRow{Role: g.Name, Sessions: g.Sessions, Unread: g.Unread, Unpriced: g.Unpriced, Cost: cents(g.Cost)})
	}
	return out
}

func stepRows(steps []report.Step) flowRows[stepRow] {
	var out flowRows[stepRow]
	for _, s := range steps {
		out = append(out, stepRow{Step: s.Name, Visits: s.Visits, Time: wholeSeconds(s.Ms)})
	}
	return out
}

// unrecordedKinds gives the kinds of tokensView among the kinds of a report, by the keys and in the order of tokensView.
func unrecordedKinds(kinds []string) []string {
	var out []string
	for _, k := range []struct{ kind, key string }{
		{"input", "input"}, {"output", "output"}, {"cacheRead", "cache-read"}, {"cacheWrite", "cache-write"},
	} {
		if slices.Contains(kinds, k.kind) {
			out = append(out, k.key)
		}
	}
	return out
}

func cents(dollars float64) float64 { return math.Round(dollars*100) / 100 }

func wholeSeconds(ms int64) time.Duration {
	return (time.Duration(ms) * time.Millisecond).Truncate(time.Second)
}

func encodeYAML(w io.Writer, v any) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	return enc.Encode(v)
}
