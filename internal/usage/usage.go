package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/hakastein/smith/agent"
	"github.com/hakastein/smith/drivers"
	"github.com/hakastein/smith/drivers/antigravity"
	"github.com/hakastein/smith/drivers/claude"
	"github.com/hakastein/smith/drivers/codex"
	"github.com/hakastein/smith/prices"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
)

type driver struct {
	sessionEnv string
	session    func(path string, from int64, catalog prices.Catalog) ([]*agent.Event, int64, error)
	unrecorded []string
	limits     func(ctx context.Context, s drivers.Settings, env []string, model string) (*agent.Limits, error)
	quotas     []quota
}

type quota struct{ name, prefix string }

var shared = []quota{{}}

func (d driver) quotaOf(model string) string {
	for _, q := range d.quotas {
		if strings.HasPrefix(model, q.prefix) {
			return q.name
		}
	}
	return ""
}

var byName = map[string]driver{
	"antigravity": {antigravity.SessionEnv, antigravity.Session, antigravity.Unrecorded, antigravity.Limits,
		[]quota{{"gemini", "gemini-"}, {"claude/gpt", ""}}},
	"claude": {claude.SessionEnv, claude.Session, nil, claude.Limits, shared},
	"codex":  {codex.SessionEnv, codex.Session, nil, codex.Limits, shared},
}

func Drivers() []string { return slices.Sorted(maps.Keys(byName)) }

func get(name string) (driver, error) {
	d, ok := byName[name]
	if !ok {
		return driver{}, fmt.Errorf("driver %q is not one of %v", name, Drivers())
	}
	return d, nil
}

// Claude Code and Codex name the fields in snake case, Antigravity CLI in camel case.
type payload struct {
	Event        string `json:"hook_event_name"`
	EventCamel   string `json:"hookEventName"`
	Session      string `json:"session_id"`
	Conversation string `json:"conversationId"`
	Journal      string `json:"transcript_path"`
	JournalCamel string `json:"transcriptPath"`
	Cwd          string `json:"cwd"`
}

// Hook records the hook event data that the harness of driver sent, and returns the event as recorded. It returns
// nil and no error when the session works in no directory with a run: such events are not kept.
func Hook(db *store.Cache, driver string, data []byte, now time.Time) (*store.Event, error) {
	if _, err := get(driver); err != nil {
		return nil, err
	}
	var p payload
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%s hook: %w", driver, err)
	}
	if p.Cwd == "" {
		return nil, nil
	}
	main, err := repo.Main(p.Cwd)
	if err != nil {
		return nil, nil
	}
	run, err := db.Run(main)
	if err != nil || run == 0 {
		return nil, err
	}
	e := store.Event{Time: now, Driver: driver, Run: run, Name: p.Event + p.EventCamel,
		Session: p.Session + p.Conversation, Journal: p.Journal + p.JournalCamel, Cwd: p.Cwd, Payload: data}
	return &e, db.Event(e)
}

func Caller() (driver, session string) {
	for _, name := range Drivers() {
		if id := os.Getenv(byName[name].sessionEnv); id != "" {
			return name, id
		}
	}
	return "", ""
}

// Without wait, an ingest already running makes this one a no-op: what it missed waits for the next ingest.
func Ingest(db *store.Cache, wait bool) error {
	lock := flock.New(db.Path + ".ingest.lock")
	if wait {
		if err := lock.Lock(); err != nil {
			return err
		}
	} else if locked, err := lock.TryLock(); err != nil || !locked {
		return err
	}
	defer lock.Unlock()

	catalogs := map[int64]prices.Catalog{}
	catalogOf := func(run int64) (prices.Catalog, error) {
		if c, ok := catalogs[run]; ok {
			return c, nil
		}
		repo, err := db.RunRepo(run)
		if err != nil {
			return nil, err
		}
		values, err := db.StoredValues(run)
		if err != nil {
			return nil, err
		}
		personalDir, err := settings.PersonalDir()
		if err != nil {
			return nil, err
		}
		// Only the prices are read here, so a harness or a program that a command would refuse does not stop the ingest.
		s, err := settings.Load(personalDir, repo, values.Layers("")...)
		if err != nil {
			return nil, err
		}
		c, err := Catalog(s)
		if err != nil {
			return nil, fmt.Errorf("prices %s: %w", s.Prices, err)
		}
		catalogs[run] = c
		return c, nil
	}
	for more := true; more; {
		more = false
		sessions, err := db.Sessions(0)
		if err != nil {
			return err
		}
		for _, s := range sessions {
			added, err := read(db, s, catalogOf)
			if err != nil {
				return err
			}
			more = more || added
		}
	}
	return nil
}

func read(db *store.Cache, s store.Session, catalogOf func(run int64) (prices.Catalog, error)) (bool, error) {
	d, err := get(s.Driver)
	if err != nil {
		return false, db.Failed(s.Journal, err)
	}
	info, err := os.Stat(s.Journal)
	if err != nil {
		return false, db.Failed(s.Journal, err)
	}
	if info.Size() == s.Next && s.Error == "" {
		return false, nil
	}
	catalog, err := catalogOf(s.Run)
	if err != nil {
		return false, db.Failed(s.Journal, err)
	}
	events, next, err := d.session(s.Journal, s.Next, catalog)
	if err != nil {
		return false, db.Failed(s.Journal, err)
	}
	return db.Read(s, batch(events, next, d.unrecorded))
}

// A turn written to the journal in several records comes as events with one MessageID; the last one holds.
func batch(events []*agent.Event, next int64, unrecorded []string) *store.Batch {
	b := &store.Batch{Next: next, Unrecorded: unrecorded}
	index := map[string]int{}
	for _, e := range events {
		if !e.Time.IsZero() {
			if b.First.IsZero() || e.Time.Before(b.First) {
				b.First = e.Time
			}
			if e.Time.After(b.Last) {
				b.Last = e.Time
			}
		}
		if e.Session != nil && e.Session.ID != "" {
			b.Session = e.Session.ID
		}
		if e.Prompt != "" {
			b.Prompts = append(b.Prompts, e.Time)
			if b.Prompt == "" {
				b.Prompt = e.Prompt
			}
		}
		if e.Subagent != "" {
			b.Children = append(b.Children, e.Subagent)
		}
		if t := e.Turn; t != nil && t.Usage != nil {
			r := store.Request{ID: t.MessageID, Time: e.Time, Model: t.Model, Usage: *t.Usage, Cost: t.Cost}
			if i, ok := index[r.ID]; ok && r.ID != "" {
				b.Requests[i] = r
				continue
			}
			index[r.ID] = len(b.Requests)
			b.Requests = append(b.Requests, r)
		}
	}
	return b
}
