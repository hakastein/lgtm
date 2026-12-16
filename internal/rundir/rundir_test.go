package rundir_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/rundir"
)

func runDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), ".lgtm")
}

func touch(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o644))
}

func TestSegmentAcceptsANameThatIsOnePathSegment(t *testing.T) {
	for _, name := range []string{"T-1", "33", "opus high", "reviewer-task", "gpt-6.3-astra", "a..b"} {
		assert.NoError(t, rundir.Segment(name), name)
	}
}

func TestSegmentRefusesWhatIsNotOnePathSegmentOrEndsABriefPath(t *testing.T) {
	bad := []string{"", ".", "..", "a/b", `a\b`, "../x", "/abs", `\abs`, `a"b`, "a'b", "a`b", "a\nb"}
	if runtime.GOOS == "windows" {
		bad = append(bad, "C:foo", "a:b", "CON", "NUL")
	}
	for _, name := range bad {
		assert.Error(t, rundir.Segment(name), "%q", name)
	}
}

func TestPathsAreBuiltUnderTheTasksFolder(t *testing.T) {
	root := runDir(t)

	briefWithModel, err := rundir.Brief(root, "T-1", "review", 2, "reviewer-task", "opus high")
	require.NoError(t, err)
	briefNoModel, err := rundir.Brief(root, "T-1", "design", 1, "architect", "")
	require.NoError(t, err)
	answerNoModel, err := rundir.Answer(root, "T-1", "design", 1, "architect", "")
	require.NoError(t, err)
	answerWithModel, err := rundir.Answer(root, "T-1", "qa", 3, "qa", "opus high")
	require.NoError(t, err)
	taskFile, err := rundir.TaskFile(root, "T-1")
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "briefs", "review", "2-reviewer-task-opus high.md"), briefWithModel)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "briefs", "design", "1-architect.md"), briefNoModel, "an empty model is left out of the brief name")
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "design", "1-architect.md"), answerNoModel, "an empty model is left out of the answer name")
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "qa", "3-qa-opus high.md"), answerWithModel)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "task.md"), taskFile)
}

func TestBuildersRefuseAnIDStepRoleOrModelThatIsNotOneSegment(t *testing.T) {
	root := runDir(t)
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, `a"b`, "a'b", "a`b", "a\nb"} {
		_, err := rundir.Brief(root, bad, "design", 1, "architect", "")
		assert.Error(t, err, "brief id %q", bad)
		_, err = rundir.Answer(root, bad, "design", 1, "architect", "")
		assert.Error(t, err, "answer id %q", bad)
		_, err = rundir.TaskFile(root, bad)
		assert.Error(t, err, "task file id %q", bad)

		_, err = rundir.Brief(root, "T-1", bad, 1, "architect", "")
		assert.Error(t, err, "brief step %q", bad)
		_, err = rundir.Answer(root, "T-1", bad, 1, "architect", "")
		assert.Error(t, err, "answer step %q", bad)

		_, err = rundir.Brief(root, "T-1", "design", 1, bad, "")
		assert.Error(t, err, "brief role %q", bad)
		_, err = rundir.Answer(root, "T-1", "design", 1, bad, "")
		assert.Error(t, err, "answer role %q", bad)

		if bad == "" {
			continue // an empty model is left out, not refused
		}
		_, err = rundir.Brief(root, "T-1", "design", 1, "architect", bad)
		assert.Error(t, err, "brief model %q", bad)
		_, err = rundir.Answer(root, "T-1", "design", 1, "architect", bad)
		assert.Error(t, err, "answer model %q", bad)
	}
}

func TestAnswersListTheFilesOfAStepOldestRoundFirstByTheNumberOfTheRound(t *testing.T) {
	root := runDir(t)
	for _, entry := range []struct {
		round       int
		role, model string
	}{
		{10, "reviewer-a", ""},
		{2, "reviewer-a", ""},
		{1, "reviewer-b", ""},
		{1, "reviewer-a", "opus high"},
	} {
		path, err := rundir.Answer(root, "T-1", "review", entry.round, entry.role, entry.model)
		require.NoError(t, err)
		touch(t, path)
	}
	attachment, err := rundir.Answer(root, "T-1", "review", 2, "reviewer-a", "")
	require.NoError(t, err)
	touch(t, filepath.Join(strings.TrimSuffix(attachment, ".md"), "shot.png"))
	touch(t, filepath.Join(root, "tasks", "T-1", "design", "1-architect.md"))
	touch(t, filepath.Join(root, "tasks", "T-2", "review", "1-reviewer-a.md"))

	got, err := rundir.Answers(root, "T-1", "review")

	require.NoError(t, err)
	want := make([]string, 0, 4)
	for _, name := range []string{"1-reviewer-a-opus high.md", "1-reviewer-b.md", "2-reviewer-a.md", "10-reviewer-a.md"} {
		want = append(want, filepath.Join(root, "tasks", "T-1", "review", name))
	}
	assert.Equal(t, want, got, "only files of that task and step are listed, oldest round first by numeric prefix")
}

func TestAnswersOfAStepWithNoFolderAreEmpty(t *testing.T) {
	got, err := rundir.Answers(runDir(t), "T-1", "design")

	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestAnswersRefuseAnIDOrStepThatIsNotOneSegment(t *testing.T) {
	root := runDir(t)
	touch(t, filepath.Join(root, "interview.md"))

	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, `a"b`, "a\nb"} {
		_, err := rundir.Answers(root, bad, "design")
		assert.Error(t, err, "id %q", bad)
		_, err = rundir.Answers(root, "T-1", bad)
		assert.Error(t, err, "step %q", bad)
	}
}

func TestRemoveDeletesTheTasksFolderAndNothingElse(t *testing.T) {
	root := runDir(t)
	touch(t, filepath.Join(root, "interview.md"))
	touch(t, filepath.Join(root, "tasks", "T-1", "design", "1-architect.md"))
	touch(t, filepath.Join(root, "tasks", "T-1", "design", "1-architect", "shot.png"))
	touch(t, filepath.Join(root, "tasks", "T-1", "briefs", "design", "1-architect.md"))
	touch(t, filepath.Join(root, "tasks", "T-1", "task.md"))
	touch(t, filepath.Join(root, "tasks", "T-2", "design", "1-architect.md"))
	touch(t, filepath.Join(root, "worktrees", "T-1", "main.go"))

	require.NoError(t, rundir.Remove(root, "T-1"))

	assert.NoDirExists(t, filepath.Join(root, "tasks", "T-1"))
	assert.FileExists(t, filepath.Join(root, "tasks", "T-2", "design", "1-architect.md"))
	assert.FileExists(t, filepath.Join(root, "interview.md"))
	assert.FileExists(t, filepath.Join(root, "worktrees", "T-1", "main.go"))
}

func TestRemoveSucceedsWhenTheTaskHasNoFolder(t *testing.T) {
	assert.NoError(t, rundir.Remove(runDir(t), "T-1"))

	root := runDir(t)
	require.NoError(t, os.MkdirAll(root, 0o755))
	assert.NoError(t, rundir.Remove(root, "T-1"))
}

func TestRemoveRefusesAnIDThatWouldLeaveTheTasksFolderAndLeavesTheRunDirectoryWhole(t *testing.T) {
	root := runDir(t)
	touch(t, filepath.Join(root, "interview.md"))
	touch(t, filepath.Join(root, "tasks", "T-1", "task.md"))
	touch(t, filepath.Join(root, "worktrees", "T-1", "main.go"))

	for _, id := range []string{"..", ".", "", "../worktrees/T-1", "a/b", `a\b`, `a"b`, "a\nb"} {
		assert.Error(t, rundir.Remove(root, id), "%q", id)
	}

	assert.FileExists(t, filepath.Join(root, "interview.md"))
	assert.FileExists(t, filepath.Join(root, "tasks", "T-1", "task.md"))
	assert.FileExists(t, filepath.Join(root, "worktrees", "T-1", "main.go"))
}

func TestAPathBuiltForABriefIsFoundInAPromptWithItsLaunch(t *testing.T) {
	root := runDir(t)
	path, err := rundir.Brief(root, "T-1", "review", 12, "reviewer-task", "opus high")
	require.NoError(t, err)

	launch, ok := rundir.ParseBrief("Follow the brief at "+path+". Reply with the first line only.", []string{"T-1"}, []string{"reviewer", "reviewer-task"})

	require.True(t, ok)
	assert.Equal(t, "tasks/T-1/briefs/review/12-reviewer-task-opus high", filepath.ToSlash(launch.Brief))
	assert.Equal(t, []any{"T-1", "reviewer-task", "opus high", 12}, []any{launch.Task, launch.Role, launch.Model, launch.Round})
}

func TestABriefWithoutAModelMatchesTheLongestKnownRoleAndLeavesModelEmpty(t *testing.T) {
	root := runDir(t)
	path, err := rundir.Brief(root, "T-1", "review", 2, "reviewer-task", "")
	require.NoError(t, err)

	launch, ok := rundir.ParseBrief(`brief: "`+path+`"`, nil, []string{"reviewer", "reviewer-task"})

	require.True(t, ok)
	assert.Equal(t, "tasks/T-1/briefs/review/2-reviewer-task", filepath.ToSlash(launch.Brief))
	assert.Equal(t, []any{"T-1", "reviewer-task", "", 2}, []any{launch.Task, launch.Role, launch.Model, launch.Round})
}

func TestANewBriefWithWindowsBackslashesIsParsed(t *testing.T) {
	launch, ok := rundir.ParseBrief(`Follow C:\repo\.lgtm\tasks\T-1\briefs\review\2-reviewer-task-opus high.md and stop.`,
		[]string{"T-1"}, []string{"reviewer", "reviewer-task"})

	require.True(t, ok)
	assert.Equal(t, "tasks/T-1/briefs/review/2-reviewer-task-opus high", strings.ReplaceAll(launch.Brief, `\`, "/"))
	assert.Equal(t, []any{"T-1", "reviewer-task", "opus high", 2}, []any{launch.Task, launch.Role, launch.Model, launch.Round})
}

func TestParseBriefStopsAtTheFirstMarkdownExtensionAndIgnoresEarlierAnswerPaths(t *testing.T) {
	for _, prompt := range []string{
		"Follow /r/.lgtm/tasks/T-1/briefs/review/2-reviewer-task.md and read design.md.",
		"Read /r/.lgtm/tasks/T-1/design/1-architect.md, then follow `/r/.lgtm/tasks/T-1/briefs/review/2-reviewer-task.md`\nwith notes.md",
		"brief: '/r/.lgtm/tasks/T-1/briefs/review/2-reviewer-task.md'",
	} {
		launch, ok := rundir.ParseBrief(prompt, []string{"T-1"}, []string{"reviewer-task"})
		require.True(t, ok, prompt)
		assert.Equal(t, "tasks/T-1/briefs/review/2-reviewer-task", launch.Brief, prompt)
		assert.Equal(t, []any{"T-1", "reviewer-task", "", 2}, []any{launch.Task, launch.Role, launch.Model, launch.Round}, prompt)
	}
}

func TestTheTaskOfANewBriefComesFromItsPathAlone(t *testing.T) {
	root := runDir(t)
	path, err := rundir.Brief(root, "T-9", "design", 1, "architect", "")
	require.NoError(t, err)

	known, ok := rundir.ParseBrief("brief "+path, []string{"T"}, []string{"architect"})
	require.True(t, ok)
	assert.Equal(t, "T-9", known.Task, "a shorter ID in the state does not take the brief")

	unknown, ok := rundir.ParseBrief("brief "+path, nil, nil)
	require.True(t, ok)
	assert.Equal(t, []any{"T-9", 1}, []any{unknown.Task, unknown.Round})
}

func TestAnUnknownRoleOfANewBriefTakesTheWholeNameEvenWhenAShorterRoleIsAPrefix(t *testing.T) {
	launch, ok := rundir.ParseBrief("/r/.lgtm/tasks/T-1/briefs/design/3-ghost.md", []string{"T-1"}, []string{"architect"})
	require.True(t, ok)
	assert.Equal(t, []any{"T-1", "ghost", "", 3}, []any{launch.Task, launch.Role, launch.Model, launch.Round})

	launch, ok = rundir.ParseBrief("/r/.lgtm/tasks/T-1/briefs/build/1-developer.md", []string{"T-1"}, []string{"dev"})
	require.True(t, ok)
	assert.Equal(t, []any{"T-1", "developer", "", 1}, []any{launch.Task, launch.Role, launch.Model, launch.Round},
		"a role prefix matches only at a hyphen boundary")
}

func TestTheOldBriefFormKeepsItsTaskRoleModelAndRound(t *testing.T) {
	launch, ok := rundir.ParseBrief("Follow the brief at /r/.lgtm/briefs/T-1-reviewer-task-opus high-2.md", []string{"T-1", "T"}, []string{"reviewer", "reviewer-task"})
	require.True(t, ok)
	assert.Equal(t, "briefs/T-1-reviewer-task-opus high-2", launch.Brief)
	assert.Equal(t, []any{"T-1", "reviewer-task", "opus high", 2}, []any{launch.Task, launch.Role, launch.Model, launch.Round})

	launch, ok = rundir.ParseBrief(`brief ".lgtm\briefs\23-architect-opus-1.md"`, []string{"23"}, []string{"architect"})
	require.True(t, ok)
	assert.Equal(t, "briefs/23-architect-opus-1", strings.ReplaceAll(launch.Brief, `\`, "/"))
	assert.Equal(t, []any{"23", "architect", "opus", 1}, []any{launch.Task, launch.Role, launch.Model, launch.Round})
}

func TestTheOldBriefFormOfAnUnknownTaskTakesTheTextBeforeTheFirstDash(t *testing.T) {
	launch, ok := rundir.ParseBrief("/r/.lgtm/briefs/X9-architect-1.md", nil, []string{"architect"})
	require.True(t, ok)
	assert.Equal(t, "briefs/X9-architect-1", launch.Brief)
	assert.Equal(t, []any{"X9", "architect", "", 1}, []any{launch.Task, launch.Role, launch.Model, launch.Round})

	launch, ok = rundir.ParseBrief("/r/.lgtm/briefs/T1-architect-1.md", []string{"T"}, []string{"architect"})
	require.True(t, ok)
	assert.Equal(t, []any{"T1", "architect", "", 1}, []any{launch.Task, launch.Role, launch.Model, launch.Round},
		"a known task matches only at a hyphen boundary")
}

func TestAPromptWithoutABriefPathHasNoLaunch(t *testing.T) {
	for _, text := range []string{
		"",
		"run the queue",
		"see /r/.lgtm/interview.md",
		"see /r/.lgtm/tasks/T-1/task.md",
		"see /r/.lgtm/tasks/T-1/design/1-architect.md",
		"see /r/tasks/T-1/briefs/design/1-architect.md",
		"see /r/.lgtm/tasks/T-1/briefs/design/architect.md",
		"see /r/.lgtm/tasks/T-1/briefs/design/1-.md",
	} {
		_, ok := rundir.ParseBrief(text, []string{"T-1"}, []string{"architect"})
		assert.False(t, ok, text)
	}
}
