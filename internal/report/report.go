package report

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/machine"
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
	ID      string  `json:"id"`
	Step    string  `json:"step"`
	Round   int     `json:"round"`
	Visits  []Visit `json:"visits"`
	OwnerMs int64   `json:"ownerMs"`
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
	// StepOrder lists the workflow's states; empty when the settings do not load.
	StepOrder []string  `json:"stepOrder"`
	Sessions  []Session `json:"sessions"`
	Drivers   []Driver  `json:"drivers"`
}

type request struct {
	time  time.Time
	model string
	usage Tokens
	cost  *float64
}

// Build returns the report on the run of repo, empty when repo has no run. roles are the role names a brief file
// name may carry; m is the workflow the settings name, nil when the settings do not load.
func Build(db *store.DB, repo string, roles []string, m *machine.Machine, now time.Time) (*Report, error) {
	r := &Report{Repo: repo, Generated: now, Tasks: []Task{}, Roles: []Group{}, Models: []Group{}, Steps: []Step{},
		Sessions: []Session{}, Drivers: []Driver{}, StepOrder: []string{}}
	if m != nil {
		r.StepOrder = m.Order()
	}
	run, err := db.Run(repo)
	if err != nil || run == 0 {
		return r, err
	}
	var started string
	if err := db.QueryRow("SELECT started FROM runs WHERE id = ?", run).Scan(&started); err != nil {
		return nil, err
	}
	r.Started = store.ParseTime(started)
	r.First, r.Last = r.Started, r.Started

	st, err := db.State(run)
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
		if brief := briefOf(s.Prompt); brief != "" {
			out.Kind, out.Brief = Role, brief
			out.Task, out.Role, out.Model, out.Round = parseBrief(brief, ids, roles)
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
		tasks[id] = task(id, st.Tasks[id], m, now)
	}
	roleTotals, modelTotals, stepTotals := map[string]*Group{}, map[string]*Group{}, map[string]*Step{}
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
			name := out.Role
			if roleTotals[name] == nil {
				roleTotals[name] = &Group{Name: name}
			}
			roleTotals[name].add(out.Totals)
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
	for _, id := range slices.Sorted(maps.Keys(tasks)) {
		t := tasks[id]
		for _, v := range t.Visits {
			if stepTotals[v.Step] == nil {
				stepTotals[v.Step] = &Step{Name: v.Step}
			}
			stepTotals[v.Step].Visits++
			stepTotals[v.Step].Ms += v.Ms
			if v.Left.After(r.Last) {
				r.Last = v.Left
			}
		}
		if t.Unrecorded == nil {
			t.Unrecorded = []string{}
		}
		r.Tasks = append(r.Tasks, *t)
	}
	for _, g := range roleTotals {
		r.Roles = append(r.Roles, *g)
	}
	for _, g := range modelTotals {
		r.Models = append(r.Models, *g)
	}
	byCost := func(a, b Group) int {
		if a.Cost != b.Cost {
			if a.Cost > b.Cost {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	}
	slices.SortFunc(r.Roles, byCost)
	slices.SortFunc(r.Models, byCost)
	for _, name := range r.StepOrder {
		if s := stepTotals[name]; s != nil {
			r.Steps = append(r.Steps, *s)
			delete(stepTotals, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(stepTotals)) {
		r.Steps = append(r.Steps, *stepTotals[name])
	}
	for _, t := range []*Totals{&r.Totals, &r.Orchestrator, &r.Unbriefed} {
		if t.Unrecorded == nil {
			t.Unrecorded = []string{}
		}
	}
	r.Drivers, err = driverStats(db, run, sessions)
	return r, err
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

func task(id string, t *workflow.Task, m *machine.Machine, now time.Time) *Task {
	out := &Task{ID: id, Step: t.Step, Round: t.Round, Visits: []Visit{}}
	for _, v := range t.Visits {
		end := v.Left
		if end.IsZero() {
			end = now
		}
		ms := end.Sub(v.Entered).Milliseconds()
		out.Visits = append(out.Visits, Visit{Step: v.Step, Round: v.Round, Outcome: v.Outcome, Entered: v.Entered, Left: v.Left, Ms: ms})
		if m == nil {
			continue
		}
		if state, _ := m.State(v.Step); state.Meta.By == machine.Owner {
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

var briefPath = regexp.MustCompile(`\.lgtm[/\\]briefs[/\\]([^/\\\n"'` + "`" + `]+?)\.md`)

func briefOf(prompt string) string {
	if m := briefPath.FindStringSubmatch(prompt); m != nil {
		return m[1]
	}
	return ""
}

// <task>-<role>[-<model>]-<round>: task ids and role names hold dashes, so the known names split it.
func parseBrief(name string, tasks, roles []string) (task, role, model string, round int) {
	rest := name
	if i := strings.LastIndex(rest, "-"); i > 0 {
		if n, err := strconv.Atoi(rest[i+1:]); err == nil {
			round, rest = n, rest[:i]
		}
	}
	task = longestPrefix(rest, tasks)
	if task == "" {
		task, _, _ = strings.Cut(rest, "-")
	}
	rest = strings.TrimPrefix(strings.TrimPrefix(rest, task), "-")
	role = longestPrefix(rest, roles)
	if role == "" {
		return task, rest, "", round
	}
	return task, role, strings.TrimPrefix(strings.TrimPrefix(rest, role), "-"), round
}

func longestPrefix(s string, names []string) string {
	best := ""
	for _, n := range names {
		if (s == n || strings.HasPrefix(s, n+"-")) && len(n) > len(best) {
			best = n
		}
	}
	return best
}

func orchestrators(db *store.DB, run int64) (map[string]bool, error) {
	rows, err := db.Query("SELECT DISTINCT driver, session FROM calls WHERE run = ? AND session != ''", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var driver, session string
		if err := rows.Scan(&driver, &session); err != nil {
			return nil, err
		}
		out[driver+"\x00"+session] = true
	}
	return out, rows.Err()
}

func activity(db *store.DB, run int64) (map[string][]request, map[string][]time.Time, error) {
	rows, err := db.Query(`SELECT r.journal, r.time, r.model, r.input, r.output, r.cache_read, r.cache_write, r.cache_write_1h,
		r.reasoning, r.cost FROM requests r JOIN sessions s ON s.journal = r.journal WHERE s.run = ? ORDER BY r.time`, run)
	if err != nil {
		return nil, nil, err
	}
	requests := map[string][]request{}
	for rows.Next() {
		var journal, at string
		var q request
		if err := rows.Scan(&journal, &at, &q.model, &q.usage.Input, &q.usage.Output, &q.usage.CacheRead, &q.usage.CacheWrite,
			&q.usage.CacheWrite1h, &q.usage.Reasoning, &q.cost); err != nil {
			rows.Close()
			return nil, nil, err
		}
		q.time = store.ParseTime(at)
		requests[journal] = append(requests[journal], q)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = db.Query(`SELECT p.journal, p.time FROM prompts p JOIN sessions s ON s.journal = p.journal WHERE s.run = ?
		ORDER BY p.time`, run)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	prompts := map[string][]time.Time{}
	for rows.Next() {
		var journal, at string
		if err := rows.Scan(&journal, &at); err != nil {
			return nil, nil, err
		}
		prompts[journal] = append(prompts[journal], store.ParseTime(at))
	}
	return requests, prompts, rows.Err()
}

func driverStats(db *store.DB, run int64, sessions []store.Session) ([]Driver, error) {
	rows, err := db.Query("SELECT driver, count(*), max(time) FROM events WHERE run = ? GROUP BY driver", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byName := map[string]*Driver{}
	for rows.Next() {
		var d Driver
		var last string
		if err := rows.Scan(&d.Name, &d.Events, &last); err != nil {
			return nil, err
		}
		d.LastEvent = store.ParseTime(last)
		byName[d.Name] = &d
	}
	for _, s := range sessions {
		if byName[s.Driver] == nil {
			byName[s.Driver] = &Driver{Name: s.Driver}
		}
		byName[s.Driver].Sessions++
	}
	out := []Driver{}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		out = append(out, *byName[name])
	}
	return out, rows.Err()
}
