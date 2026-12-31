// Package rundir owns the file layout of a run's .lgtm directory: building and validating task paths, writing answers
// and attachments, checking step launch collisions, removing a task's folder, and parsing brief paths out of prompts.
package rundir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	dirName      = ".lgtm"
	briefsDir    = "briefs"
	commandsDir  = "commands"
	helpersDir   = "helpers"
	taskFileName = "task.md"
	interview    = "interview.md"
	workflowsDir = "workflows"
)

// gitignore ignores everything in the run directory but the workflows and itself. The anchored /* matches only
// the entries of the run directory, so the files inside workflows/ stay tracked.
const gitignore = "/*\n!/.gitignore\n!/workflows/\n"

// Launch is what a brief path in a session's prompt names.
type Launch struct {
	Brief   string
	Task    string
	Step    string
	Slot    string
	Model   string
	Round   int
	Attempt int
}

// LaunchKey identifies one launch (slot or helper) at a step for collision checking.
type LaunchKey struct {
	Slot  string
	Model string
}

// Root returns the run directory under main.
func Root(main string) string {
	return filepath.Join(main, dirName)
}

// Workflows returns the folder of the repository's workflows in the run directory root.
func Workflows(root string) string {
	return filepath.Join(root, workflowsDir)
}

// Interview returns the path of the owner's words, which the orchestrator records, in the run directory root.
func Interview(root string) string {
	return filepath.Join(root, interview)
}

// Init creates the run directory root and writes its .gitignore when the file does not exist yet; an existing file
// is left as it is.
func Init(root string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(root, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(gitignore); err != nil {
		f.Close()
		return err
	}
	return f.Close()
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

// Step refuses a step name Segment refuses or a reserved task-directory entry (briefs, commands, task.md).
func Step(name string) error {
	if err := Segment(name); err != nil {
		return err
	}
	if name == briefsDir || name == commandsDir || name == taskFileName {
		return fmt.Errorf("%s is a reserved step name", name)
	}
	return nil
}

// Brief returns the path of a launch's brief under root.
func Brief(root, id, step string, round, attempt int, slot, model string) (string, error) {
	stem, err := launchStem(id, step, round, attempt, slot, model)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, briefsDir, step, stem+".md"), nil
}

// HelperBrief scopes a helper brief under its parent's slot and optional model
// suffix so distinct parent brief stems (by model suffix or attempt) do not collide.
func HelperBrief(root, id, step, parentSlot, parentModel string, round, attempt int, helperSlot, helperModel string) (string, error) {
	if err := Segment(parentSlot); err != nil {
		return "", err
	}
	parentDir := parentSlot
	if parentModel != "" {
		if err := Segment(parentModel); err != nil {
			return "", err
		}
		parentDir = parentSlot + "-" + parentModel
	}
	stem, err := launchStem(id, step, round, attempt, helperSlot, helperModel)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, briefsDir, step, helpersDir, parentDir, stem+".md"), nil
}

// Command returns the path of the output of the n-th command a step runs when the task enters it for round.
func Command(root, id, step string, round, n int) (string, error) {
	if err := Segment(id); err != nil {
		return "", err
	}
	if err := Step(step); err != nil {
		return "", err
	}
	if round < 1 || n < 1 {
		return "", fmt.Errorf("command %d of round %d: round and index start at 1", n, round)
	}
	return filepath.Join(root, "tasks", id, commandsDir, step, fmt.Sprintf("%d-%d.yaml", round, n)), nil
}

// Create writes a file of the run directory, creating its folders and replacing an earlier file.
func Create(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// FillCommand replaces the file Create made for the output of a command. It refuses when the file is gone: its task was
// deleted meanwhile.
func FillCommand(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// Answer returns the path of a launch's answer under root.
func Answer(root, id, step string, round, attempt int, slot, model string) (string, error) {
	stem, err := launchStem(id, step, round, attempt, slot, model)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, step, stem+".md"), nil
}

func launchStem(id, step string, round, attempt int, slot, model string) (string, error) {
	if err := Segment(id); err != nil {
		return "", err
	}
	if err := Step(step); err != nil {
		return "", err
	}
	if err := Segment(slot); err != nil {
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
	if attempt < 1 {
		return "", fmt.Errorf("attempt %d must be at least 1", attempt)
	}
	prefix := strconv.Itoa(round)
	if attempt > 1 {
		prefix = fmt.Sprintf("%d.%d", round, attempt)
	}
	if model == "" {
		return fmt.Sprintf("%s-%s", prefix, slot), nil
	}
	return fmt.Sprintf("%s-%s-%s", prefix, slot, model), nil
}

// FileModel reads the model out of the name of a launch file of slot: empty when the name carries none, and false when
// path is no launch file of slot.
func FileModel(path, slot string) (string, bool) {
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	stem, isMarkdown := strings.CutSuffix(name, ".md")
	_, rest, hasRound := strings.Cut(stem, "-")
	if !isMarkdown || !hasRound {
		return "", false
	}
	if rest == slot {
		return "", true
	}
	return strings.CutPrefix(rest, slot+"-")
}

// TaskFile returns the path of the task file under root.
func TaskFile(root, id string) (string, error) {
	if err := Segment(id); err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks", id, taskFileName), nil
}

// Write stores a launch's answer at answerPath, which must be a .md file under root, and replaces the attachments
// folder beside it with attachments. All attachments are validated and read before anything is written.
func Write(root, answerPath string, answer []byte, attachments []string) error {
	if root == "" || answerPath == "" {
		return errors.New("answer path is empty")
	}
	cleanRoot := filepath.Clean(root)
	cleanAns := filepath.Clean(answerPath)
	rel, err := filepath.Rel(cleanRoot, cleanAns)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("answer path %q is outside run directory %q", answerPath, root)
	}
	if !strings.HasSuffix(cleanAns, ".md") {
		return fmt.Errorf("answer path %q must end in .md", answerPath)
	}
	return writeAnswerFiles(cleanAns, strings.TrimSuffix(cleanAns, ".md"), answer, attachments)
}

func writeAnswerFiles(answerPath, attachDir string, answer []byte, attachments []string) error {
	type fileData struct {
		name string
		data []byte
	}
	seen := make(map[string]bool, len(attachments))
	files := make([]fileData, 0, len(attachments))
	for _, src := range attachments {
		if src == "" {
			return errors.New("attachment path is empty")
		}
		base := filepath.Base(src)
		if err := Segment(base); err != nil {
			return fmt.Errorf("attachment %s: %w", src, err)
		}
		if seen[base] {
			return fmt.Errorf("duplicate attachment name %q", base)
		}
		seen[base] = true
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("attachment %s: %w", src, err)
		}
		files = append(files, fileData{name: base, data: data})
	}
	if err := os.MkdirAll(filepath.Dir(answerPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(answerPath, answer, 0o644); err != nil {
		return err
	}
	if err := os.RemoveAll(attachDir); err != nil {
		return err
	}
	if len(files) > 0 {
		if err := os.MkdirAll(attachDir, 0o755); err != nil {
			return err
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(attachDir, f.name), f.data, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// Remove deletes tasks/<id>/ under root. It refuses an ID Segment refuses, and succeeds when the folder does not exist.
func Remove(root, id string) error {
	if err := Segment(id); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(root, "tasks", id))
}

// CheckStepLaunches refuses launches (slots and helpers) whose slot or model ends in .md, share a stem, or do
// not split unambiguously back to their own (slot, model) against the step's slots.
func CheckStepLaunches(launches []LaunchKey) error {
	slotSet := make(map[string]bool, len(launches))
	slots := make([]string, 0, len(launches))
	for _, l := range launches {
		if err := Segment(l.Slot); err != nil {
			return fmt.Errorf("slot %q: %w", l.Slot, err)
		}
		if strings.HasSuffix(strings.ToLower(l.Slot), ".md") {
			return fmt.Errorf("slot %q must not end in .md", l.Slot)
		}
		if l.Model != "" {
			if err := Segment(l.Model); err != nil {
				return fmt.Errorf("model %q: %w", l.Model, err)
			}
			if strings.HasSuffix(strings.ToLower(l.Model), ".md") {
				return fmt.Errorf("model %q must not end in .md", l.Model)
			}
		}
		if !slotSet[l.Slot] {
			slotSet[l.Slot] = true
			slots = append(slots, l.Slot)
		}
	}
	seen := make(map[string]bool, len(launches))
	for _, l := range launches {
		stem := l.Slot
		if l.Model != "" {
			stem += "-" + l.Model
		}
		folded := strings.ToLower(stem)
		if strings.HasSuffix(folded, ".md") {
			return fmt.Errorf("launch name %s ends in .md", stem)
		}
		if seen[folded] {
			return fmt.Errorf("duplicate launch name %s", stem)
		}
		seen[folded] = true
		gotSlot, gotModel := splitSlotModel(stem, slots)
		if gotSlot != l.Slot || gotModel != l.Model {
			return fmt.Errorf("launch name %s reads as another slot's", stem)
		}
	}
	return nil
}

var (
	newBriefPath = regexp.MustCompile(`\.lgtm[/\\](tasks[/\\]([^/\\\r\n"'` + "`" + `]+)[/\\]briefs[/\\]([^/\\\r\n"'` + "`" + `]+)[/\\](?:helpers[/\\][^/\\\r\n"'` + "`" + `]+[/\\])?(\d+)(?:\.(\d+))?-([^/\\\r\n"'` + "`" + `]+?))\.md`)
	oldBriefPath = regexp.MustCompile(`\.lgtm[/\\](briefs[/\\]([^/\\\r\n"'` + "`" + `]+?))\.md`)
)

// ParseBrief finds a brief path in text and returns its launch. It reads both the tasks/<id>/briefs/<step>/ form
// (with optional .<attempt>) and the older briefs/<id>-<slot>[-<model>]-<round>.md form.
func ParseBrief(text string, tasks []string, slotsFor func(task, step string) []string) (Launch, bool) {
	if m := newBriefPath.FindStringSubmatch(text); m != nil {
		round, err := strconv.Atoi(m[4])
		if err != nil || round < 1 {
			return Launch{}, false
		}
		attempt := 1
		if m[5] != "" {
			attempt, err = strconv.Atoi(m[5])
			if err != nil || attempt < 1 {
				return Launch{}, false
			}
		}
		var slots []string
		if slotsFor != nil {
			slots = slotsFor(m[2], m[3])
		}
		slot, model := splitSlotModel(m[6], slots)
		return Launch{
			Brief:   strings.ReplaceAll(m[1], `\`, "/"),
			Task:    m[2],
			Step:    m[3],
			Slot:    slot,
			Model:   model,
			Round:   round,
			Attempt: attempt,
		}, true
	}
	if m := oldBriefPath.FindStringSubmatch(text); m != nil {
		task, slot, model, round := parseOldBrief(m[2], tasks, slotsFor)
		return Launch{
			Brief:   strings.ReplaceAll(m[1], `\`, "/"),
			Task:    task,
			Slot:    slot,
			Model:   model,
			Round:   round,
			Attempt: 1,
		}, true
	}
	return Launch{}, false
}

// <task>-<slot>[-<model>]-<round>: task IDs and slot names hold dashes, so the known names split it.
func parseOldBrief(name string, tasks []string, slotsFor func(task, step string) []string) (task, slot, model string, round int) {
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
	var slots []string
	if slotsFor != nil {
		slots = slotsFor(task, "")
	}
	slot, model = splitSlotModel(rest, slots)
	return task, slot, model, round
}

func splitSlotModel(rest string, slots []string) (slot, model string) {
	slot = longestPrefix(rest, slots)
	if slot == "" {
		return rest, ""
	}
	return slot, strings.TrimPrefix(strings.TrimPrefix(rest, slot), "-")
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
