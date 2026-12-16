// Package rundir owns the file layout of a run's .lgtm directory: building and validating task paths, listing a
// step's answers, removing a task's folder, and parsing brief paths back out of session prompts.
package rundir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Launch is what a brief path in a session's prompt names.
type Launch struct {
	Brief string
	Task  string
	Role  string
	Model string
	Round int
}

// Segment refuses a name that is not one path segment, or that contains a character a brief path ends at.
func Segment(name string) error {
	if name == "" {
		return errors.New("path segment is empty")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) || !filepath.IsLocal(name) {
		return fmt.Errorf("%q is not one path segment", name)
	}
	if strings.ContainsAny(name, "\"'`\r\n") {
		return fmt.Errorf("%q contains a character not allowed in a file name", name)
	}
	return nil
}

// Brief returns the path of a launch's brief under root.
func Brief(root, id, step string, round int, role, model string) (string, error) {
	file, err := launchFile(id, step, round, role, model)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, "briefs", step, file), nil
}

// Answer returns the path of a launch's answer under root.
func Answer(root, id, step string, round int, role, model string) (string, error) {
	file, err := launchFile(id, step, round, role, model)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, step, file), nil
}

func launchFile(id, step string, round int, role, model string) (string, error) {
	for _, seg := range []string{id, step, role} {
		if err := Segment(seg); err != nil {
			return "", err
		}
	}
	if model != "" {
		if err := Segment(model); err != nil {
			return "", err
		}
	}
	if round < 1 {
		return "", fmt.Errorf("round %d must be at least 1", round)
	}
	if model == "" {
		return fmt.Sprintf("%d-%s.md", round, role), nil
	}
	return fmt.Sprintf("%d-%s-%s.md", round, role, model), nil
}

// TaskFile returns the path of the task file under root.
func TaskFile(root, id string) (string, error) {
	if err := Segment(id); err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, "task.md"), nil
}

// Answers lists the existing answer files of step for task id under root, oldest round first by the numeric round
// prefix. Attachment folders are skipped; a missing step folder returns an empty list.
func Answers(root, id, step string) ([]string, error) {
	if err := Segment(id); err != nil {
		return nil, err
	}
	if err := Segment(step); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "tasks", id, step)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type item struct {
		numbered bool
		round    int
		name     string
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		it := item{name: name}
		if prefix, _, ok := strings.Cut(name, "-"); ok {
			if n, err := strconv.Atoi(prefix); err == nil {
				it.numbered, it.round = true, n
			}
		}
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b item) int {
		if a.numbered != b.numbered {
			if a.numbered {
				return -1
			}
			return 1
		}
		if a.round != b.round {
			return a.round - b.round
		}
		return strings.Compare(a.name, b.name)
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = filepath.Join(dir, it.name)
	}
	return out, nil
}

// Remove deletes tasks/<id>/ under root. It refuses an ID Segment refuses, and succeeds when the folder does not exist.
func Remove(root, id string) error {
	if err := Segment(id); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(root, "tasks", id))
}

var (
	newBriefPath = regexp.MustCompile(`\.lgtm[/\\](tasks[/\\]([^/\\\r\n"'` + "`" + `]+)[/\\]briefs[/\\][^/\\\r\n"'` + "`" + `]+[/\\](\d+)-([^/\\\r\n"'` + "`" + `]+?))\.md`)
	oldBriefPath = regexp.MustCompile(`\.lgtm[/\\](briefs[/\\]([^/\\\r\n"'` + "`" + `]+?))\.md`)
)

// ParseBrief finds a brief path in text and returns its launch. It reads both the tasks/<id>/briefs/<step>/ form and
// the older briefs/<id>-<role>[-<model>]-<round>.md form.
func ParseBrief(text string, tasks, roles []string) (Launch, bool) {
	if m := newBriefPath.FindStringSubmatch(text); m != nil {
		round, _ := strconv.Atoi(m[3])
		role, model := splitRoleModel(m[4], roles)
		return Launch{
			Brief: strings.ReplaceAll(m[1], `\`, "/"),
			Task:  m[2],
			Role:  role,
			Model: model,
			Round: round,
		}, true
	}
	if m := oldBriefPath.FindStringSubmatch(text); m != nil {
		task, role, model, round := parseOldBrief(m[2], tasks, roles)
		return Launch{
			Brief: strings.ReplaceAll(m[1], `\`, "/"),
			Task:  task,
			Role:  role,
			Model: model,
			Round: round,
		}, true
	}
	return Launch{}, false
}

// <task>-<role>[-<model>]-<round>: task IDs and role names hold dashes, so the known names split it.
func parseOldBrief(name string, tasks, roles []string) (task, role, model string, round int) {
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
	role, model = splitRoleModel(rest, roles)
	return task, role, model, round
}

func splitRoleModel(rest string, roles []string) (role, model string) {
	role = longestPrefix(rest, roles)
	if role == "" {
		return rest, ""
	}
	return role, strings.TrimPrefix(strings.TrimPrefix(rest, role), "-")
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
