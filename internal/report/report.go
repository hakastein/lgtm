package report

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/workflow"
)

const (
	Role         = "role"
	Orchestrator = "orchestrator"
	Unbriefed    = "unbriefed"
)

type Tokens struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cacheRead"`
	CacheWrite   int64 `json:"cacheWrite"`
	CacheWrite1h int64 `json:"cacheWrite1h"`
	Reasoning    int64 `json:"reasoning"`
}

func (t *Tokens) add(u Tokens) {
	t.Input += u.Input
	t.Output += u.Output
	t.CacheRead += u.CacheRead
	t.CacheWrite += u.CacheWrite
	t.CacheWrite1h += u.CacheWrite1h
	t.Reasoning += u.Reasoning
}

// WaitMs is the time between the end of a turn and the next prompt; for the orchestrator, the owner's time.
type Totals struct {
	Sessions   int      `json:"sessions"`
	Unread     int      `json:"unread"`
	Requests   int      `json:"requests"`
	Unpriced   int      `json:"unpriced"`
	Tokens     Tokens   `json:"tokens"`
	Cost       float64  `json:"cost"`
	ActiveMs   int64    `json:"activeMs"`
	WaitMs     int64    `json:"waitMs"`
	Unrecorded []string `json:"unrecorded"`
}

func (t *Totals) add(u Totals) {
	t.Sessions += u.Sessions
	t.Unread += u.Unread
	t.Requests += u.Requests
	t.Unpriced += u.Unpriced
	t.Tokens.add(u.Tokens)
	t.Cost += u.Cost
	t.ActiveMs += u.ActiveMs
	t.WaitMs += u.WaitMs
	for _, f := range u.Unrecorded {
		if !slices.Contains(t.Unrecorded, f) {
			t.Unrecorded = append(t.Unrecorded, f)
		}
	}
}

type Session struct {
	Journal string    `json:"journal"`
	Driver  string    `json:"driver"`
	ID      string    `json:"id"`
	Parent  string    `json:"parent"`
	Kind    string    `json:"kind"`
	Brief   string    `json:"brief"`
	Task    string    `json:"task"`
	Role    string    `json:"role"`
	Model   string    `json:"model"`
	Round   int       `json:"round"`
	Models  []string  `json:"models"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Prompts int       `json:"prompts"`
	Error   string    `json:"error"`
	Totals
}

type Visit struct {
	Step    string    `json:"step"`
	Round   int       `json:"round"`
	Outcome string    `json:"outcome"`
	Entered time.Time `json:"entered"`
	Left    time.Time `json:"left"`
	Ms      int64     `json:"ms"`
}

type Task struct {
	ID       string  `json:"id"`
	Workflow string  `json:"workflow"`
	Reason   string  `json:"reason"`
	Step     string  `json:"step"`
	Round    int     `json:"round"`
	Visits   []Visit `json:"visits"`
	OwnerMs  int64   `json:"ownerMs"`
	Totals
}

type Group struct {
	Name string `json:"name"`
	Totals
}

type Step struct {
	Name   string `json:"name"`
	Visits int    `json:"visits"`
	Ms     int64  `json:"ms"`
}

type Driver struct {
	Name      string    `json:"name"`
	Events    int       `json:"events"`
	LastEvent time.Time `json:"lastEvent"`
	Sessions  int       `json:"sessions"`
	// Totals sums the sessions the driver recorded.
	Totals Totals `json:"totals"`
}

type Report struct {
	Repo         string    `json:"repo"`
	Generated    time.Time `json:"generated"`
	Started      time.Time `json:"started"`
	First        time.Time `json:"first"`
	Last         time.Time `json:"last"`
	Totals       Totals    `json:"totals"`
	Orchestrator Totals    `json:"orchestrator"`
	Unbriefed    Totals    `json:"unbriefed"`
	Tasks        []Task    `json:"tasks"`
	Roles        []Group   `json:"roles"`
	Models       []Group   `json:"models"`
	Steps        []Step    `json:"steps"`
	StepOrder    []string  `json:"stepOrder"`
	Sessions     []Session `json:"sessions"`
	Drivers      []Driver  `json:"drivers"`
}

type request struct {
	time  time.Time
	model string
	usage Tokens
	cost  *float64
}

type briefMatch struct {
	task  string
	role  string
	model string
	round int
}

// Build returns the report on the run of repo, empty when repo has no run.
func Build(db *store.Reader, repo string, now time.Time) (*Report, error) {
	r := &Report{Repo: repo, Generated: now, Tasks: []Task{}, Roles: []Group{}, Models: []Group{}, Steps: []Step{},
		Sessions: []Session{}, Drivers: []Driver{}, StepOrder: []string{}}
	run, err := db.Run(repo)
	if err != nil || run == 0 {
		return r, err
	}
	if r.Started, err = db.Started(run); err != nil {
		return nil, err
	}
	r.First, r.Last = r.Started, r.Started

	st, err := db.State(run)
	if err != nil {
		return nil, err
	}
	taskStates, err := db.RunTaskStates(run)
	if err != nil {
		return nil, err
	}
	callers, err := orchestrators(db, run)
	if err != nil {
		return nil, err
	}
	sessions, err := db.Sessions(run)
	if err != nil {
		return nil, err
	}
	requests, prompts, err := activity(db, run)
	if err != nil {
		return nil, err
	}

	ids := st.IDs()

	// Build StepOrder and gate sets from stored task_states.
	seenStep := map[string]bool{}
	ownerSteps := map[string]map[string]bool{}
	// Per-(task, step) slot -> role map, covering both task_assignments and visit_briefs (including helpers).
	type taskStep struct{ task, step string }
	slotToRole := map[taskStep]map[string]string{}
	addSlotRole := func(taskID, step, slot, role string) {
		if slot == "" {
			return
		}
		if role == "" {
			role = slot
		}
		k := taskStep{taskID, step}
		if slotToRole[k] == nil {
			slotToRole[k] = map[string]string{}
		}
		slotToRole[k][slot] = role
	}

	for _, id := range ids {
		for _, spec := range taskStates[id] {
			if spec.Kind != workflow.KindWorkflow && spec.Kind != workflow.KindExit {
				if !seenStep[spec.Name] {
					seenStep[spec.Name] = true
					r.StepOrder = append(r.StepOrder, spec.Name)
				}
			}
			if spec.Kind == workflow.KindGate {
				if ownerSteps[id] == nil {
					ownerSteps[id] = map[string]bool{}
				}
				ownerSteps[id][spec.Name] = true
			}
			for _, a := range spec.Slots {
				addSlotRole(id, spec.Name, a.Slot, a.Role)
			}
		}
	}

	// Build exact brief_path attribution index from launch_reports and populate helper slots from visit_briefs.
	byBriefSuffix := map[string]briefMatch{}
	for _, id := range ids {
		t := st.Tasks[id]
		for _, v := range t.Visits {
			for _, b := range v.Briefs {
				if b.Slot != "" {
					addSlotRole(id, v.Step, b.Slot, b.Role)
				}
			}
			for _, lr := range v.Reports {
				addSlotRole(id, v.Step, lr.Slot, lr.Role)
				if lr.BriefPath != "" {
					norm := strings.ReplaceAll(lr.BriefPath, `\`, "/")
					role := lr.Role
					if role == "" {
						role = lr.Slot
					}
					m := briefMatch{task: id, role: role, model: lr.Model, round: v.Round}
					byBriefSuffix[norm] = m
					if _, after, ok := strings.Cut(norm, "/.lgtm/"); ok {
						byBriefSuffix[after] = m
					}
				}
			}
		}
	}

	slotsFor := func(taskID, step string) []string {
		m := slotToRole[taskStep{taskID, step}]
		if len(m) == 0 && step == "" {
			// Legacy briefs/<id>-<slot>[-<model>]-<round>.md have no step: collect all known slots for task.
			all := map[string]bool{}
			for k, sm := range slotToRole {
				if k.task == taskID {
					for sl := range sm {
						all[sl] = true
					}
				}
			}
			return slices.Sorted(maps.Keys(all))
		}
		return slices.Sorted(maps.Keys(m))
	}

	byJournal := map[string]*Session{}
	for _, s := range sessions {
		out := &Session{Journal: s.Journal, Driver: s.Driver, ID: s.ID, Parent: s.Parent, First: s.First, Last: s.Last,
			Error: s.Error, Models: []string{}}
		out.Sessions = 1
		if s.Error != "" {
			out.Unread = 1
		}
		out.Unrecorded = []string{}
		for _, f := range s.Unrecorded {
			if key, ok := tokenKeys[f]; ok {
				out.Unrecorded = append(out.Unrecorded, key)
			}
		}
		if launch, ok := rundir.ParseBrief(s.Prompt, ids, slotsFor); ok {
			out.Kind, out.Brief = Role, launch.Brief
			if exact, found := byBriefSuffix[launch.Brief+".md"]; found {
				out.Task, out.Role, out.Model, out.Round = exact.task, exact.role, exact.model, exact.round
			} else {
				role := launch.Slot
				if mapped := slotToRole[taskStep{launch.Task, launch.Step}][launch.Slot]; mapped != "" {
					role = mapped
				}
				out.Task, out.Role, out.Model, out.Round = launch.Task, role, launch.Model, launch.Round
			}
		} else if s.Parent == "" && callers[s.Driver+"\x00"+s.ID] {
			out.Kind = Orchestrator
		}
		tally(out, requests[s.Journal], prompts[s.Journal])
		byJournal[s.Journal] = out
	}
	for _, s := range sessions {
		inherit(byJournal[s.Journal], byJournal, 0)
	}

	tasks := map[string]*Task{}
	for _, id := range ids {
		tasks[id] = buildTask(id, st.Tasks[id], ownerSteps[id], now)
	}
	modelTotals := map[string]*Group{}
	for _, s := range sessions {
		out := byJournal[s.Journal]
		r.Sessions = append(r.Sessions, *out)
		r.Totals.add(out.Totals)
		switch out.Kind {
		case Orchestrator:
			r.Orchestrator.add(out.Totals)
		case Unbriefed:
			r.Unbriefed.add(out.Totals)
		case Role:
			if tasks[out.Task] == nil {
				tasks[out.Task] = &Task{ID: out.Task, Visits: []Visit{}}
			}
			tasks[out.Task].add(out.Totals)
		}
		if !out.First.IsZero() && out.First.Before(r.First) {
			r.First = out.First
		}
		if out.Last.After(r.Last) {
			r.Last = out.Last
		}
		counted := map[string]bool{}
		for _, q := range requests[s.Journal] {
			if modelTotals[q.model] == nil {
				modelTotals[q.model] = &Group{Name: q.model, Totals: Totals{Unrecorded: []string{}}}
			}
			g := modelTotals[q.model]
			if !counted[q.model] {
				counted[q.model] = true
				g.add(Totals{Sessions: 1, Unrecorded: out.Unrecorded})
			}
			g.Requests++
			g.Tokens.add(q.usage)
			if q.cost == nil {
				g.Unpriced++
			} else {
				g.Cost += *q.cost
			}
		}
	}
	var visits []Visit
	for _, id := range slices.Sorted(maps.Keys(tasks)) {
		t := tasks[id]
		visits = append(visits, t.Visits...)
		for _, v := range t.Visits {
			if v.Left.After(r.Last) {
				r.Last = v.Left
			}
		}
		if t.Unrecorded == nil {
			t.Unrecorded = []string{}
		}
		r.Tasks = append(r.Tasks, *t)
	}
	r.Roles = groupByRole(r.Sessions)
	r.Steps = groupByStep(visits, r.StepOrder)
	for _, g := range modelTotals {
		r.Models = append(r.Models, *g)
	}
	slices.SortFunc(r.Models, byCost)
	for _, t := range []*Totals{&r.Totals, &r.Orchestrator, &r.Unbriefed} {
		if t.Unrecorded == nil {
			t.Unrecorded = []string{}
		}
	}
	r.Drivers, err = driverStats(db, run, r.Sessions)
	return r, err
}

// TaskSummary is a task with its sessions by role and its visits by step.
type TaskSummary struct {
	Task
	Roles []Group
	Steps []Step
}

// TaskSummary returns the summary of task id, false when the report does not hold the task.
func (r *Report) TaskSummary(id string) (TaskSummary, bool) {
	i := slices.IndexFunc(r.Tasks, func(t Task) bool { return t.ID == id })
	if i < 0 {
		return TaskSummary{}, false
	}
	var sessions []Session
	for _, s := range r.Sessions {
		if s.Task == id {
			sessions = append(sessions, s)
		}
	}
	t := r.Tasks[i]
	return TaskSummary{Task: t, Roles: groupByRole(sessions), Steps: groupByStep(t.Visits, r.StepOrder)}, true
}

func groupByRole(sessions []Session) []Group {
	byName := map[string]*Group{}
	for _, s := range sessions {
		if s.Kind != Role {
			continue
		}
		if byName[s.Role] == nil {
			byName[s.Role] = &Group{Name: s.Role}
		}
		byName[s.Role].add(s.Totals)
	}
	out := []Group{}
	for _, g := range byName {
		out = append(out, *g)
	}
	slices.SortFunc(out, byCost)
	return out
}

func byCost(a, b Group) int {
	return cmp.Or(cmp.Compare(b.Cost, a.Cost), strings.Compare(a.Name, b.Name))
}

// groupByStep puts the steps in the given order, then the steps outside it by name.
func groupByStep(visits []Visit, order []string) []Step {
	byName := map[string]*Step{}
	for _, v := range visits {
		if byName[v.Step] == nil {
			byName[v.Step] = &Step{Name: v.Step}
		}
		byName[v.Step].Visits++
		byName[v.Step].Ms += v.Ms
	}
	out := []Step{}
	for _, name := range order {
		if s := byName[name]; s != nil {
			out = append(out, *s)
			delete(byName, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		out = append(out, *byName[name])
	}
	return out
}

// Journals name the token kinds they lack by smith's usage fields; the report uses the keys of Tokens.
var tokenKeys = map[string]string{"inputTokens": "input", "outputTokens": "output", "cacheReadInputTokens": "cacheRead",
	"cacheCreationInputTokens": "cacheWrite", "cacheCreation1hInputTokens": "cacheWrite1h", "reasoningOutputTokens": "reasoning"}

func inherit(s *Session, all map[string]*Session, depth int) {
	if s.Kind != "" {
		return
	}
	parent := all[s.Parent]
	if parent == nil || depth > 32 {
		s.Kind = Unbriefed
		return
	}
	inherit(parent, all, depth+1)
	s.Kind, s.Task, s.Role, s.Model, s.Round = parent.Kind, parent.Task, parent.Role, parent.Model, parent.Round
}

func buildTask(id string, t *pipeline.Task, owners map[string]bool, now time.Time) *Task {
	out := &Task{
		ID:       id,
		Workflow: t.Workflow,
		Reason:   t.Reason,
		Step:     t.Step,
		Round:    t.Round,
		Visits:   []Visit{},
	}
	for _, v := range t.Visits {
		end := v.Left
		if end.IsZero() {
			end = now
		}
		ms := end.Sub(v.Entered).Milliseconds()
		out.Visits = append(out.Visits, Visit{Step: v.Step, Round: v.Round, Outcome: v.Outcome, Entered: v.Entered, Left: v.Left, Ms: ms})
		if owners[v.Step] {
			out.OwnerMs += ms
		}
	}
	return out
}

// A turn runs from a prompt to the last request before the next prompt; the rest up to that prompt is waiting.
func tally(s *Session, requests []request, prompts []time.Time) {
	s.Prompts = len(prompts)
	s.Requests = len(requests)
	for _, q := range requests {
		s.Tokens.add(q.usage)
		if q.cost == nil {
			s.Unpriced++
		} else {
			s.Cost += *q.cost
		}
		if !slices.Contains(s.Models, q.model) {
			s.Models = append(s.Models, q.model)
		}
	}
	if len(prompts) == 0 {
		if len(requests) > 0 {
			s.ActiveMs = requests[len(requests)-1].time.Sub(requests[0].time).Milliseconds()
		}
		return
	}
	i := 0
	for i < len(requests) && requests[i].time.Before(prompts[0]) {
		i++
	}
	for n, start := range prompts {
		end := start
		for i < len(requests) && (n+1 == len(prompts) || requests[i].time.Before(prompts[n+1])) {
			end = requests[i].time
			i++
		}
		s.ActiveMs += end.Sub(start).Milliseconds()
		if n+1 < len(prompts) {
			s.WaitMs += prompts[n+1].Sub(end).Milliseconds()
		}
	}
}

func orchestrators(db *store.Reader, run int64) (map[string]bool, error) {
	sessions, err := db.CallerSessions(run)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, s := range sessions {
		out[s.Driver+"\x00"+s.Session] = true
	}
	return out, nil
}

func activity(db *store.Reader, run int64) (map[string][]request, map[string][]time.Time, error) {
	stored, err := db.Requests(run)
	if err != nil {
		return nil, nil, err
	}
	requests := map[string][]request{}
	for journal, qs := range stored {
		for _, q := range qs {
			u := q.Usage
			requests[journal] = append(requests[journal], request{time: q.Time, model: q.Model, cost: q.Cost,
				usage: Tokens{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadInputTokens,
					CacheWrite: u.CacheCreationInputTokens, CacheWrite1h: u.CacheCreation1hInputTokens, Reasoning: u.ReasoningOutputTokens}})
		}
	}
	prompts, err := db.Prompts(run)
	if err != nil {
		return nil, nil, err
	}
	return requests, prompts, nil
}

func driverStats(db *store.Reader, run int64, sessions []Session) ([]Driver, error) {
	events, err := db.EventsByDriver(run)
	if err != nil {
		return nil, err
	}
	byName := map[string]*Driver{}
	for _, e := range events {
		byName[e.Driver] = &Driver{Name: e.Driver, Events: e.Events, LastEvent: e.Last}
	}
	for _, s := range sessions {
		if byName[s.Driver] == nil {
			byName[s.Driver] = &Driver{Name: s.Driver}
		}
		byName[s.Driver].Sessions++
		byName[s.Driver].Totals.add(s.Totals)
	}
	out := []Driver{}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		if byName[name].Totals.Unrecorded == nil {
			byName[name].Totals.Unrecorded = []string{}
		}
		out = append(out, *byName[name])
	}
	return out, nil
}
