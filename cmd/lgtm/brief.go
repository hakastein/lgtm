package main

import (
	_ "embed"
	"os"
	"strings"
	"text/template"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/rundir"
)

//go:embed brief.md.tmpl
var briefText string

var briefTemplate = template.Must(template.New("brief").Funcs(template.FuncMap{
	"inc":    func(i int) int { return i + 1 },
	"indent": func(text string) string { return strings.ReplaceAll(text, "\n", "\n   ") },
	"join":   strings.Join,
}).Parse(briefText))

type brief struct {
	Task, Step, Slot string
	TaskFile         string
	Interview        string
	Worktree         string
	WorktreeExists   bool
	Soul             string
	Skills           []string
	Instructions     []instructionView
	// Attachments are the files of the brief: an answer is followed by the folder of what it attached, and the outputs
	// of the step's commands come last.
	Attachments []string
	Helpers     []briefHelper
	// Outcomes and Report are empty in the brief of a helper: it answers the role that called it.
	Outcomes []taskOutcomeView
	Report   string
}

type briefHelper struct{ Role, Brief string }

// writeBriefs writes the briefs of launches and of their helpers. With onlyMissing it leaves the ones on disk alone.
func (r *run) writeBriefs(task *pipeline.Task, launches []pipeline.Launch, onlyMissing bool) error {
	write := func(path string, b brief) error {
		if onlyMissing && exists(path) {
			return nil
		}
		var text strings.Builder
		if err := briefTemplate.Execute(&text, b); err != nil {
			return err
		}
		return rundir.Create(path, []byte(text.String()))
	}
	for _, l := range launches {
		if l.Reported() {
			continue
		}
		b, err := r.brief(task, l.Brief)
		if err != nil {
			return err
		}
		if b.Report, err = reportCommand(r.taskID, l.Brief.Slot, l.FileModel); err != nil {
			return err
		}
		b.Outcomes = outcomeViews(l.Outcomes)
		for _, h := range l.Helpers {
			b.Helpers = append(b.Helpers, briefHelper{Role: h.Brief.Role, Brief: h.BriefPath})
			helper, err := r.brief(task, h.Brief)
			if err != nil {
				return err
			}
			if err := write(h.BriefPath, helper); err != nil {
				return err
			}
		}
		if err := write(l.BriefPath, b); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) brief(task *pipeline.Task, v pipeline.VisitBrief) (brief, error) {
	root := rundir.Root(r.main)
	taskFile, err := rundir.TaskFile(root, r.taskID)
	if err != nil {
		return brief{}, err
	}
	items, worktree := r.briefItems(v), task.CurrentVisit().Worktree
	b := brief{
		Task: r.taskID, Step: task.Step, Slot: v.Slot,
		TaskFile:       taskFile,
		Worktree:       worktree,
		WorktreeExists: worktree != "" && exists(worktree),
		Soul:           items.soul,
		Skills:         items.skills,
		Instructions:   items.instructions,
	}
	if interview := rundir.Interview(root); exists(interview) {
		b.Interview = interview
	}
	for _, path := range items.attachments {
		b.Attachments = append(b.Attachments, path)
		if folder, isAnswer := strings.CutSuffix(path, ".md"); isAnswer && exists(folder) {
			b.Attachments = append(b.Attachments, folder)
		}
	}
	b.Attachments = append(b.Attachments, items.commands...)
	return b, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
