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

const (
	dirName      = ".lgtm"
	briefsDir    = "briefs"
	taskFileName = "task.md"
)

// Launch is what a brief path in a session's prompt names.
type Launch struct {
	Brief string
	Task  string
	Role  string
	Model string
	Round int
}

// Root returns the run directory under main.
func Root(main string) string {
	return filepath.Join(main, dirName)
}

// Segment refuses a name that is not one path segment, begins with '-', or contains a character a brief path ends at.
func Segment(name string) error {
	if name == "" {
		return errors.New("path segment is empty")
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("%q must not begin with '-'", name)
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) || !filepath.IsLocal(name) {
		return fmt.Errorf("%q is not one path segment", name)
	}
	if strings.ContainsAny(name, "\"'`\r\n") {
		return fmt.Errorf("%q contains a character not allowed in a file name", name)
	}
	return nil
}

// Step refuses a step name Segment refuses or a reserved task-directory entry (briefs, task.md).
func Step(name string) error {
	if err := Segment(name); err != nil {
		return err
	}
	if name == briefsDir || name == taskFileName {
		return fmt.Errorf("%s is a reserved step name", name)
	}
	return nil
}

// Brief returns the path of a launch's brief under root.
func Brief(root, id, step string, round int, role, model string) (string, error) {
	stem, err := launchStem(id, step, round, role, model)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, briefsDir, step, stem+".md"), nil
}

// Answer returns the path of a launch's answer under root.
func Answer(root, id, step string, round int, role, model string) (string, error) {
	stem, err := launchStem(id, step, round, role, model)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, step, stem+".md"), nil
}

func launchStem(id, step string, round int, role, model string) (string, error) {
	if err := Segment(id); err != nil {
		return "", err
	}
	if err := Step(step); err != nil {
		return "", err
	}
	if err := Segment(role); err != nil {
		return "", err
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
		return fmt.Sprintf("%d-%s", round, role), nil
	}
	return fmt.Sprintf("%d-%s-%s", round, role, model), nil
}

// TaskFile returns the path of the task file under root.
func TaskFile(root, id string) (string, error) {
	if err := Segment(id); err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, taskFileName), nil
}

// Write stores a launch's answer and replaces its attachments folder with attachments, returning the answer's path.
// All paths and attachments are validated and read before anything is written.
func Write(root, id, step string, round int, role, model string, answer []byte, attachments []string) (string, error) {
	stem, err := launchStem(id, step, round, role, model)
	if err != nil {
		return "", err
	}
	type fileData struct {
		name string
		data []byte
	}
	seen := make(map[string]bool, len(attachments))
	files := make([]fileData, 0, len(attachments))
	for _, src := range attachments {
		if src == "" {
			return "", errors.New("attachment path is empty")
		}
		base := filepath.Base(src)
		if err := Segment(base); err != nil {
			return "", fmt.Errorf("attachment %s: %w", src, err)
		}
		if seen[base] {
			return "", fmt.Errorf("duplicate attachment name %q", base)
		}
		seen[base] = true
		data, err := os.ReadFile(src)
		if err != nil {
			return "", fmt.Errorf("attachment %s: %w", src, err)
		}
		files = append(files, fileData{name: base, data: data})
	}
	stepDir := filepath.Join(root, "tasks", id, step)
	answerPath := filepath.Join(stepDir, stem+".md")
	attachDir := filepath.Join(stepDir, stem)
	if err := os.MkdirAll(stepDir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(answerPath, answer, 0o644); err != nil {
		return "", err
	}
	if err := os.RemoveAll(attachDir); err != nil {
		return "", err
	}
	if len(files) > 0 {
		if err := os.MkdirAll(attachDir, 0o755); err != nil {
			return "", err
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(attachDir, f.name), f.data, 0o644); err != nil {
				return "", err
			}
		}
	}
	return answerPath, nil
}

// Answers lists the existing answer files of step for task id under root, oldest round first by the numeric round
// prefix. Only files named <n>-<name>.md with n >= 1 and a valid segment name are listed; a missing step folder
// returns an empty list.
func Answers(root, id, step string) ([]string, error) {
	if err := Segment(id); err != nil {
		return nil, err
	}
	if err := Step(step); err != nil {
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
		round int
		name  string
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		stem, ok := strings.CutSuffix(name, ".md")
		if !ok {
			continue
		}
		prefix, rest, ok := strings.Cut(stem, "-")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(prefix)
		if err != nil || n < 1 || strconv.Itoa(n) != prefix {
			continue
		}
		if err := Segment(rest); err != nil {
			continue
		}
		items = append(items, item{round: n, name: name})
	}
	slices.SortFunc(items, func(a, b item) int {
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

// TaskAnswers returns the existing answer files of task id for each step in steps that has answers, keyed by step,
// oldest round first. Steps without answers are omitted; a task with no answers gives an empty map.
func TaskAnswers(root, id string, steps []string) (map[string][]string, error) {
	if err := Segment(id); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, step := range steps {
		answers, err := Answers(root, id, step)
		if err != nil {
			return nil, err
		}
		if len(answers) > 0 {
			out[step] = answers
		}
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

// CheckLaunch refuses a launch whose <role>[-<model>] stem ends in .md or does not split back into role and model against roles.
func CheckLaunch(role, model string, roles []string) error {
	stem := role
	if model != "" {
		stem += "-" + model
	}
	if strings.HasSuffix(stem, ".md") {
		return fmt.Errorf("launch name %s ends in .md", stem)
	}
	gotRole, gotModel := splitRoleModel(stem, roles)
	if gotRole != role || gotModel != model {
		return fmt.Errorf("launch name %s reads as another role's", stem)
	}
	return nil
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
