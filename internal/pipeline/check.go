package pipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

type Level string

const (
	OK   Level = "ok"
	Fail Level = "FAIL"
	Warn Level = "WARN"
	Skip Level = "--"
)

// Finding is what lgtm check has to say about a workflow; only a Fail keeps a run from starting.
type Finding struct {
	Level Level
	Text  string
}

// Performer is one agent a run would launch for a slot or a helper; a slot with two models has two.
type Performer struct {
	At      string // "task.build.developer", as in Finding
	Harness string // empty when no selector matches and lgtm runs outside a harness session
	Model   settings.Model
}

// Check probes every step of the workflow for what a run would miss there: files, skills, models, programs, and names
// of launch files that collide. It runs no command. The performers include those of the dynamic briefs it skips.
func (e Env) Check(ctx context.Context) ([]Finding, []Performer) {
	var out []Finding
	var performers []Performer
	add := func(level Level, format string, args ...any) {
		out = append(out, Finding{level, fmt.Sprintf(format, args...)})
	}
	for _, loop := range e.Snap.Graph.Unlimited() {
		add(Warn, "workflow.%s: loop %s has no limit and no gate (may not end)", e.Snap.Name, strings.Join(loop, " → "))
	}
	taskFile, _ := rundir.TaskFile(e.root(), e.ID)
	probe := workflow.TaskContext{
		ID: e.ID, Workflow: e.Snap.Name, Reason: "check", Round: 1, Repo: e.Repo, RunDir: e.root(), Worktree: e.Repo,
		TaskFile: taskFile, Answers: map[string][]string{},
	}
	worktree, _ := e.Snap.Worktree(ctx, e.Repo, probe)
	dir := commandDir(e.Repo, worktree)
	for _, name := range e.Snap.Graph.Order {
		st, _ := e.Snap.Graph.Step(name)
		if st.Kind != workflow.KindAgent && st.Kind != workflow.KindGate {
			continue
		}
		where := e.Snap.Name + "." + name
		probe.Step = name
		briefs, _, err := e.Snap.ProbeEnter(ctx, name, probe)
		if err != nil {
			add(Fail, "%s: %v", where, err)
			continue
		}
		var keys []rundir.LaunchKey
		for _, launch := range briefs {
			for _, b := range append([]workflow.Brief{launch}, launch.Helpers...) {
				at := where
				if b.Slot != "" {
					at += "." + b.Slot
				}
				switch {
				case b.DynamicSkipped && b.DynamicError != "":
					add(Skip, "%s: dynamic brief skipped: %s", at, b.DynamicError)
				case b.DynamicSkipped:
					add(Skip, "%s: dynamic brief skipped", at)
				}
				for _, problem := range e.briefProblems(b, dir) {
					add(Fail, "%s: %s", at, problem)
				}
				if b.Slot == "" {
					continue
				}
				models := e.Settings.ResolveModels(e.Snap.Name, name, b.Slot, b.Role)
				if len(models) == 0 && !b.DynamicSkipped {
					add(Fail, "%s: no models configured for role %s (set models.%s or models.default)", at, b.Role, b.Role)
				}
				harness := e.Harness(e.Snap.Name, name, b.Slot, b.Role)
				for _, m := range models {
					performers = append(performers, Performer{At: at, Harness: harness, Model: m})
				}
				keys = append(keys, launchKeys(b.Slot, models)...)
			}
		}
		if err := rundir.CheckStepLaunches(keys); err != nil {
			add(Fail, "%s: %v", where, err)
		}
	}
	return out, performers
}

func (e Env) briefProblems(b workflow.Brief, dir string) []string {
	var out []string
	missing := func(kind, file string) {
		if _, ok := e.Settings.File(e.Repo, file); file != "" && !ok {
			out = append(out, fmt.Sprintf("%s %s is not found", kind, file))
		}
	}
	missing("soul", b.Soul)
	for _, it := range b.Items {
		switch it.Kind {
		case "file":
			missing("file", it.Value)
		case "skill":
			if !e.Settings.SkillExists(e.Repo, it.Value) {
				out = append(out, fmt.Sprintf("skill %s is in no skill directory", it.Value))
			}
		}
	}
	for _, c := range workflow.DistinctCommands(b.Commands) {
		if err := workflow.CheckProgram(c.Program, dir, e.Settings.AllowedPrograms); err != nil {
			out = append(out, err.Error())
		}
	}
	return out
}
