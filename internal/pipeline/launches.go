package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

// ResumeNew is Launch.Resume of a launch that continues a role no agent has worked in yet.
const ResumeNew = "new"

// Launch is one agent of the step a task stands at: a slot on one of its live models.
type Launch struct {
	Brief VisitBrief
	Model settings.Model
	// FileModel is the model as the names of the launch's files and --model carry it; empty when the slot runs one model.
	FileModel  string
	Attempt    int
	BriefPath  string
	AnswerPath string
	// Report is the launch's active report: nil before the first one, without an outcome after a relaunch.
	Report *LaunchReport
	// Resume is the brief of the agent the launch continues, ResumeNew, or empty when its brief resumes no role.
	Resume   string
	Outcomes []workflow.OutcomeSpec
	Helpers  []Helper
}

type Helper struct {
	Brief     VisitBrief
	Model     settings.Model
	BriefPath string
}

func (l Launch) Reported() bool { return l.Report != nil && l.Report.Outcome != "" }

// Launches returns the launches of the step t stands at, in the order of the workflow; none anywhere but at an agent
// step. It refuses a slot without a live model and names of launch files that collide.
func (e Env) Launches(t *Task) ([]Launch, error) {
	v := t.CurrentVisit()
	if v == nil {
		return nil, nil
	}
	st, ok := e.Snap.Graph.Step(v.Step)
	if !ok || st.Kind != workflow.KindAgent {
		return nil, nil
	}
	var out []Launch
	var keys []rundir.LaunchKey
	for _, b := range v.Briefs {
		if b.Kind != "slot" {
			continue
		}
		launches, err := e.slotLaunches(t, v, st, b)
		if err != nil {
			return nil, err
		}
		for _, l := range launches {
			keys = append(keys, rundir.LaunchKey{Slot: b.Slot, Model: l.FileModel})
		}
		for _, h := range v.helpers(b.Seq) {
			models, err := e.models(t.Workflow, v.Step, h.Slot, h.Role)
			if err != nil {
				return nil, err
			}
			keys = append(keys, launchKeys(h.Slot, models)...)
		}
		out = append(out, launches...)
	}
	return out, rundir.CheckStepLaunches(keys)
}

func (e Env) slotLaunches(t *Task, v *Visit, st workflow.StepSpec, b VisitBrief) ([]Launch, error) {
	models, err := e.models(t.Workflow, v.Step, b.Slot, b.Role)
	if err != nil {
		return nil, err
	}
	keys := launchKeys(b.Slot, models)
	var out []Launch
	for i, m := range matchReports(v.Reports, b.Slot, modelNames(models)) {
		l := Launch{Brief: b, Model: models[i], FileModel: keys[i].Model, Report: m}
		if m != nil {
			l.Attempt, l.BriefPath, l.AnswerPath = m.Attempt, m.BriefPath, m.AnswerPath
		} else {
			l.Attempt = v.lastAttempt(b.Slot, l.FileModel) + 1
		}
		if l.BriefPath == "" {
			if l.BriefPath, err = rundir.Brief(e.root(), e.ID, v.Step, v.Round, l.Attempt, b.Slot, l.FileModel); err != nil {
				return nil, err
			}
		}
		if l.AnswerPath == "" {
			if l.AnswerPath, err = rundir.Answer(e.root(), e.ID, v.Step, v.Round, l.Attempt, b.Slot, l.FileModel); err != nil {
				return nil, err
			}
		}
		if b.ResumeRole != "" {
			l.Resume = t.Resume(b.ResumeRole, l.Model.String(), b.ResumeInWorkflow, &e.Snap.Graph)
			if l.Resume == "" {
				l.Resume = ResumeNew
			}
		}
		for _, s := range st.Slots {
			if s.Slot == b.Slot {
				l.Outcomes = s.Outcomes
			}
		}
		if l.Helpers, err = e.helperLaunches(t, v, l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

func (e Env) helperLaunches(t *Task, v *Visit, l Launch) ([]Helper, error) {
	// A brief written while the slot ran several models keeps its model in the name after the slot is down to one.
	parentModel, ok := rundir.FileModel(l.BriefPath, l.Brief.Slot)
	if !ok {
		parentModel = l.FileModel
	}
	var out []Helper
	for _, h := range v.helpers(l.Brief.Seq) {
		models, err := e.models(t.Workflow, v.Step, h.Slot, h.Role)
		if err != nil {
			return nil, err
		}
		for i, key := range launchKeys(h.Slot, models) {
			path, err := rundir.HelperBrief(e.root(), e.ID, v.Step, l.Brief.Slot, parentModel, v.Round, l.Attempt, h.Slot, key.Model)
			if err != nil {
				return nil, err
			}
			out = append(out, Helper{Brief: h, Model: models[i], BriefPath: path})
		}
	}
	return out, nil
}

func launchKeys(slot string, models []settings.Model) []rundir.LaunchKey {
	out := make([]rundir.LaunchKey, len(models))
	for i, m := range models {
		out[i].Slot = slot
		if len(models) > 1 {
			out[i].Model = m.String()
		}
	}
	return out
}

func modelNames(models []settings.Model) []string {
	out := make([]string, len(models))
	for i, m := range models {
		out[i] = m.String()
	}
	return out
}

func (v *Visit) helpers(parent int) []VisitBrief {
	var out []VisitBrief
	for _, b := range v.Briefs {
		if b.Kind == "helper" && b.ParentSeq != nil && *b.ParentSeq == parent {
			out = append(out, b)
		}
	}
	return out
}

// lastAttempt is the newest attempt whose files carry the names of slot and fileModel, compared as a file system that
// ignores case does; 0 when there is none.
func (v *Visit) lastAttempt(slot, fileModel string) int {
	last := 0
	for _, r := range v.Reports {
		if r.Slot != slot {
			continue
		}
		path := r.BriefPath
		if path == "" {
			path = r.AnswerPath
		}
		model, ok := rundir.FileModel(path, slot)
		if path == "" {
			model, ok = r.Model, true
		}
		if ok && strings.EqualFold(model, fileModel) {
			last = max(last, r.Attempt)
		}
	}
	return last
}

func (v *Visit) addReport(r LaunchReport) LaunchReport {
	r.Seq = 1
	for _, other := range v.Reports {
		if other.Slot == r.Slot {
			r.Seq = max(r.Seq, other.Seq+1)
		}
	}
	v.Reports = append(v.Reports, r)
	return r
}

func (v *Visit) report(slot string, seq int) *LaunchReport {
	i := slices.IndexFunc(v.Reports, func(r LaunchReport) bool { return r.Slot == slot && r.Seq == seq })
	return &v.Reports[i]
}

// Launch returns the launch of slot that model names: by the model with its effort, or by the model alone when one
// launch runs it. An empty model names the only launch of the slot.
func (e Env) Launch(t *Task, slot, model string) (Launch, error) {
	if _, err := t.Slot(&e.Snap.Graph, slot); err != nil {
		return Launch{}, fmt.Errorf("task %s: %w", e.ID, err)
	}
	all, err := e.Launches(t)
	if err != nil {
		return Launch{}, err
	}
	var names []string
	var named []Launch
	for _, l := range all {
		if l.Brief.Slot != slot {
			continue
		}
		if model != "" && l.Model.String() == model {
			return l, nil
		}
		names = append(names, l.Model.String())
		if model == "" || l.Model.Name == model {
			named = append(named, l)
		}
	}
	switch {
	case len(named) == 1:
		return named[0], nil
	case model == "":
		return Launch{}, fmt.Errorf("slot %s: --model is required: choose one of %s", slot, strings.Join(names, ", "))
	default:
		return Launch{}, fmt.Errorf("slot %s: model %q is not one of %s", slot, model, strings.Join(names, ", "))
	}
}

// Report is what a launch reports about itself.
type Report struct {
	Slot, Model, Outcome, Reason, Reroute string
}

// Report records r in t. The answer belongs at the AnswerPath of the report it returns.
func (e Env) Report(ctx context.Context, t *Task, r Report, now time.Time) (LaunchReport, error) {
	slot, err := t.Slot(&e.Snap.Graph, r.Slot)
	if err != nil {
		return LaunchReport{}, fmt.Errorf("task %s: %w", e.ID, err)
	}
	if err := CheckReport(slot, r.Outcome, r.Reason, r.Reroute); err != nil {
		return LaunchReport{}, fmt.Errorf("task report: %w", err)
	}
	if r.Reroute != "" {
		if err := e.checkRerouteTarget(ctx, r.Reroute); err != nil {
			return LaunchReport{}, err
		}
	}
	l, err := e.Launch(t, r.Slot, r.Model)
	if err != nil {
		return LaunchReport{}, err
	}
	if l.Reported() {
		return LaunchReport{}, fmt.Errorf("slot %q already reported %q; run lgtm task relaunch %s %s first", r.Slot, l.Report.Outcome, e.ID, r.Slot)
	}
	v := t.CurrentVisit()
	var done LaunchReport
	if l.Report != nil {
		done = *l.Report
	}
	for _, other := range v.Reports {
		if other.Slot == r.Slot && other.Seq == done.Seq {
			continue
		}
		if strings.EqualFold(filepath.Clean(other.AnswerPath), filepath.Clean(l.AnswerPath)) {
			return LaunchReport{}, fmt.Errorf("answer path %s collides with slot %q", l.AnswerPath, other.Slot)
		}
	}
	done = LaunchReport{
		Seq: done.Seq, Slot: r.Slot, Attempt: l.Attempt, Role: slot.Role, Model: l.Model.String(),
		BriefPath: l.BriefPath, AnswerPath: l.AnswerPath,
		Outcome: r.Outcome, Reason: r.Reason, RerouteWorkflow: r.Reroute, ReportedAt: now,
	}
	if l.Report == nil {
		return v.addReport(done), nil
	}
	*v.report(r.Slot, done.Seq) = done
	return done, nil
}

// Relaunch supersedes the launch of slot on model and opens its next attempt, which it returns.
func (e Env) Relaunch(t *Task, slot, model string) (Launch, error) {
	l, err := e.Launch(t, slot, model)
	if err != nil {
		return Launch{}, err
	}
	v := t.CurrentVisit()
	last := max(1, v.lastAttempt(slot, l.FileModel))
	if l.Report != nil {
		v.report(slot, l.Report.Seq).Superseded = true
		last = max(last, l.Report.Attempt)
	}
	next := LaunchReport{Slot: slot, Attempt: last + 1, Role: l.Brief.Role, Model: l.Model.String()}
	if next.BriefPath, err = rundir.Brief(e.root(), e.ID, v.Step, v.Round, next.Attempt, slot, l.FileModel); err != nil {
		return Launch{}, err
	}
	if next.AnswerPath, err = rundir.Answer(e.root(), e.ID, v.Step, v.Round, next.Attempt, slot, l.FileModel); err != nil {
		return Launch{}, err
	}
	v.addReport(next)
	return e.Launch(t, slot, l.Model.String())
}

func (e Env) checkRerouteTarget(ctx context.Context, target string) error {
	personalDir, err := settings.PersonalDir()
	if err != nil {
		return err
	}
	d, err := workflow.Find(personalDir, e.Repo, target)
	if err != nil {
		return fmt.Errorf("reroute target: %w", err)
	}
	if _, err := d.Build(ctx); err != nil {
		return fmt.Errorf("reroute target %q: %w", target, err)
	}
	return nil
}
