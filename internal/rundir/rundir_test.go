package rundir_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/rundir"
)

func runDir(t *testing.T) string {
	t.Helper()
	return rundir.Root(t.TempDir())
}

func touch(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o644))
}

func fixedSlots(slots ...string) func(task, step string) []string {
	return func(string, string) []string { return slots }
}

func TestSegmentAcceptsANameThatIsOnePathSegment(t *testing.T) {
	for _, name := range []string{"T-1", "33", "opus high", "reviewer-task", "gpt-6.3-astra", "a..b"} {
		assert.NoError(t, rundir.Segment(name), name)
	}
}

func TestRootIsTheLgtmDirectoryUnderMain(t *testing.T) {
	assert.Equal(t, filepath.Join("/m", ".lgtm"), rundir.Root("/m"))
}

func TestSegmentRefusesWhatIsNotOnePathSegmentOrEndsABriefPath(t *testing.T) {
	bad := []string{"", ".", "..", "-h", "-", "a/b", `a\b`, "../x", "/abs", `\abs`, `a"b`, "a'b", "a`b", "a\nb"}
	if runtime.GOOS == "windows" {
		bad = append(bad, "C:foo", "a:b", "CON", "NUL")
	}
	for _, name := range bad {
		assert.Error(t, rundir.Segment(name), "%q", name)
	}
}

func TestStepAcceptsNormalNamesAndRefusesReservedAndInvalidSegments(t *testing.T) {
	for _, ok := range []string{"design", "design-review", "qa"} {
		assert.NoError(t, rundir.Step(ok), ok)
	}
	for _, bad := range []string{"briefs", "commands", "task.md", "", ".", "..", "-h", "a/b", `a\b`} {
		assert.Error(t, rundir.Step(bad), "%q", bad)
	}
}

func TestPathsFormatAttemptOneWithoutDotAndLaterAttemptsWithDotBeforeHyphen(t *testing.T) {
	root := runDir(t)

	briefA1, err := rundir.Brief(root, "T-1", "review", 2, 1, "reviewer-task", "opus high")
	require.NoError(t, err)
	briefA1NoModel, err := rundir.Brief(root, "T-1", "design", 1, 1, "architect", "")
	require.NoError(t, err)
	briefA2, err := rundir.Brief(root, "T-1", "review", 2, 2, "reviewer-task", "opus high")
	require.NoError(t, err)
	briefA3NoModel, err := rundir.Brief(root, "T-1", "design", 1, 3, "architect", "")
	require.NoError(t, err)
	answerA1, err := rundir.Answer(root, "T-1", "design", 1, 1, "architect", "")
	require.NoError(t, err)
	answerA2WithModel, err := rundir.Answer(root, "T-1", "qa", 3, 2, "qa", "opus high")
	require.NoError(t, err)
	taskFile, err := rundir.TaskFile(root, "T-1")
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "briefs", "review", "2-reviewer-task-opus high.md"), briefA1)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "briefs", "design", "1-architect.md"), briefA1NoModel)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "briefs", "review", "2.2-reviewer-task-opus high.md"), briefA2)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "briefs", "design", "1.3-architect.md"), briefA3NoModel)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "design", "1-architect.md"), answerA1)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "qa", "3.2-qa-opus high.md"), answerA2WithModel)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "task.md"), taskFile)
}

func TestBuildersRefuseInvalidSegmentsAndNonPositiveRoundOrAttempt(t *testing.T) {
	root := runDir(t)
	for _, bad := range []string{"", ".", "..", "-h", "a/b", `a\b`, `a"b`, "a'b", "a`b", "a\nb"} {
		_, err := rundir.Brief(root, bad, "design", 1, 1, "architect", "")
		assert.Error(t, err, "brief id %q", bad)
		_, err = rundir.Answer(root, bad, "design", 1, 1, "architect", "")
		assert.Error(t, err, "answer id %q", bad)
		_, err = rundir.TaskFile(root, bad)
		assert.Error(t, err, "task file id %q", bad)

		_, err = rundir.Brief(root, "T-1", bad, 1, 1, "architect", "")
		assert.Error(t, err, "brief step %q", bad)
		_, err = rundir.Answer(root, "T-1", bad, 1, 1, "architect", "")
		assert.Error(t, err, "answer step %q", bad)

		_, err = rundir.Brief(root, "T-1", "design", 1, 1, bad, "")
		assert.Error(t, err, "brief slot %q", bad)
		_, err = rundir.Answer(root, "T-1", "design", 1, 1, bad, "")
		assert.Error(t, err, "answer slot %q", bad)

		if bad == "" {
			continue
		}
		_, err = rundir.Brief(root, "T-1", "design", 1, 1, "architect", bad)
		assert.Error(t, err, "brief model %q", bad)
		_, err = rundir.Answer(root, "T-1", "design", 1, 1, "architect", bad)
		assert.Error(t, err, "answer model %q", bad)
	}
	for _, n := range []int{0, -1} {
		_, err := rundir.Brief(root, "T-1", "design", n, 1, "architect", "")
		assert.Error(t, err, "round %d", n)
		_, err = rundir.Brief(root, "T-1", "design", 1, n, "architect", "")
		assert.Error(t, err, "attempt %d", n)
		_, err = rundir.Answer(root, "T-1", "design", 1, n, "architect", "")
		assert.Error(t, err, "answer attempt %d", n)
	}
}

func TestWriteStoresEachAttemptSeparatelyAndReplacesOnlyItsOwnAttachmentsFolder(t *testing.T) {
	root := runDir(t)
	src := t.TempDir()
	firstShot := filepath.Join(src, "first.png")
	secondShot := filepath.Join(src, "second.png")
	logFile := filepath.Join(src, "run.log")
	require.NoError(t, os.WriteFile(firstShot, []byte("first-img"), 0o644))
	require.NoError(t, os.WriteFile(secondShot, []byte("second-img"), 0o644))
	require.NoError(t, os.WriteFile(logFile, []byte("log-data"), 0o644))

	a1Answer := filepath.Join(root, "tasks", "T-1", "qa", "1-qa-opus high.md")
	a1Attach := filepath.Join(root, "tasks", "T-1", "qa", "1-qa-opus high")
	a2Answer := filepath.Join(root, "tasks", "T-1", "qa", "1.2-qa-opus high.md")
	a2Attach := filepath.Join(root, "tasks", "T-1", "qa", "1.2-qa-opus high")

	require.NoError(t, rundir.Write(root, a1Answer, []byte("FAIL\nfirst\n"), []string{firstShot, logFile}))

	require.NoError(t, rundir.Write(root, a2Answer, []byte("PASS\nsecond\n"), []string{secondShot}))

	body1, err := os.ReadFile(a1Answer)
	require.NoError(t, err)
	assert.Equal(t, "FAIL\nfirst\n", string(body1), "attempt 1 stays intact when attempt 2 is written")
	assert.FileExists(t, filepath.Join(a1Attach, "first.png"))
	assert.FileExists(t, filepath.Join(a1Attach, "run.log"))

	body2, err := os.ReadFile(a2Answer)
	require.NoError(t, err)
	assert.Equal(t, "PASS\nsecond\n", string(body2))
	data, err := os.ReadFile(filepath.Join(a2Attach, "second.png"))
	require.NoError(t, err)
	assert.Equal(t, "second-img", string(data))

	require.NoError(t, rundir.Write(root, a2Answer, []byte("PASS\nthird\n"), nil))
	assert.NoDirExists(t, a2Attach)
	assert.FileExists(t, filepath.Join(a1Attach, "first.png"))
}

func TestWriteRefusesInvalidAttachmentsBeforeWritingAnything(t *testing.T) {
	srcA, srcB := t.TempDir(), t.TempDir()
	dupA := filepath.Join(srcA, "shot.png")
	dupB := filepath.Join(srcB, "shot.png")
	dash := filepath.Join(srcA, "-h")
	keep := filepath.Join(srcA, "keep.png")
	require.NoError(t, os.WriteFile(dupA, []byte("a"), 0o644))
	require.NoError(t, os.WriteFile(dupB, []byte("b"), 0o644))
	require.NoError(t, os.WriteFile(dash, []byte("c"), 0o644))
	require.NoError(t, os.WriteFile(keep, []byte("keep-data"), 0o644))

	for name, attachments := range map[string][]string{
		"duplicate base name": {dupA, dupB},
		"unreadable file":     {dupA, filepath.Join(srcA, "missing.png")},
		"empty path":          {""},
		"invalid base name":   {dash},
	} {
		t.Run(name, func(t *testing.T) {
			root := runDir(t)
			wantAnswer := filepath.Join(root, "tasks", "T-1", "qa", "1-qa.md")
			attachDir := filepath.Join(root, "tasks", "T-1", "qa", "1-qa")

			err := rundir.Write(root, wantAnswer, []byte("DONE\n"), attachments)

			assert.Error(t, err)
			assert.NoFileExists(t, wantAnswer)
			assert.NoDirExists(t, attachDir)
		})
	}

	root := runDir(t)
	firstAnswer := filepath.Join(root, "tasks", "T-1", "qa", "1-qa.md")
	require.NoError(t, rundir.Write(root, firstAnswer, []byte("FAIL\nfirst\n"), []string{keep}))
	require.Error(t, rundir.Write(root, firstAnswer, []byte("PASS\nsecond\n"), []string{dupA, dupB}))
	body, err := os.ReadFile(firstAnswer)
	require.NoError(t, err)
	assert.Equal(t, "FAIL\nfirst\n", string(body))
	assert.FileExists(t, filepath.Join(root, "tasks", "T-1", "qa", "1-qa", "keep.png"))
}

func TestCheckStepLaunchesRefusesCollisionsAmbiguousSplitsAndMdSuffixAcrossSlotsAndHelpers(t *testing.T) {
	t.Run("accepts unambiguous multi-slot multi-model and helper launches", func(t *testing.T) {
		assert.NoError(t, rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "reviewer", Model: "sonnet"},
			{Slot: "reviewer", Model: "neon"},
			{Slot: "reviewer-task", Model: ""},
			{Slot: "writer", Model: ""},
		}))
	})

	t.Run("refuses slot plus model colliding with another slot", func(t *testing.T) {
		err := rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "reviewer", Model: "opus"},
			{Slot: "reviewer", Model: "sonnet"},
			{Slot: "reviewer-opus", Model: ""},
		})
		assert.Error(t, err)
	})

	t.Run("refuses prefix ambiguity where stem parses as another slot", func(t *testing.T) {
		err := rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "a", Model: "b-c"},
			{Slot: "a-b", Model: ""},
		})
		assert.Error(t, err)
	})

	t.Run("refuses helper colliding with a seated slot stem", func(t *testing.T) {
		err := rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "dev", Model: "opus"},
			{Slot: "dev-opus", Model: ""}, // helper whose slot matches dev + opus
		})
		assert.Error(t, err)
	})

	t.Run("refuses duplicate stems", func(t *testing.T) {
		err := rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "reviewer", Model: "opus"},
			{Slot: "reviewer", Model: "opus"},
		})
		assert.Error(t, err)
	})

	t.Run("refuses slot or model ending in .md", func(t *testing.T) {
		assert.Error(t, rundir.CheckStepLaunches([]rundir.LaunchKey{{Slot: "notes.md", Model: ""}}))
		assert.Error(t, rundir.CheckStepLaunches([]rundir.LaunchKey{{Slot: "reviewer", Model: "opus.md"}}))
	})

	t.Run("refuses case-insensitive stem collisions", func(t *testing.T) {
		assert.Error(t, rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "review", Model: ""},
			{Slot: "Review", Model: ""},
		}))
		assert.Error(t, rundir.CheckStepLaunches([]rundir.LaunchKey{
			{Slot: "reviewer", Model: "Opus"},
			{Slot: "reviewer", Model: "opus"},
		}))
	})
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

	for _, id := range []string{"..", ".", "", "-h", "../worktrees/T-1", "a/b", `a\b`, `a"b`, "a\nb"} {
		assert.Error(t, rundir.Remove(root, id), "%q", id)
	}

	assert.FileExists(t, filepath.Join(root, "interview.md"))
	assert.FileExists(t, filepath.Join(root, "tasks", "T-1", "task.md"))
	assert.FileExists(t, filepath.Join(root, "worktrees", "T-1", "main.go"))
}

func TestParseBriefExtractsStepRoundAttemptSlotAndModel(t *testing.T) {
	root := runDir(t)

	pathA1, err := rundir.Brief(root, "T-1", "review", 12, 1, "reviewer-task", "opus high")
	require.NoError(t, err)
	launch, ok := rundir.ParseBrief("Follow the brief at "+pathA1+". Reply.", []string{"T-1"}, fixedSlots("reviewer", "reviewer-task"))
	require.True(t, ok)
	assert.Equal(t, "tasks/T-1/briefs/review/12-reviewer-task-opus high", filepath.ToSlash(launch.Brief))
	assert.Equal(t, rundir.Launch{
		Brief:   "tasks/T-1/briefs/review/12-reviewer-task-opus high",
		Task:    "T-1",
		Step:    "review",
		Slot:    "reviewer-task",
		Model:   "opus high",
		Round:   12,
		Attempt: 1,
	}, launch)

	pathA2, err := rundir.Brief(root, "T-1", "review", 12, 2, "reviewer-task", "opus high")
	require.NoError(t, err)
	launch2, ok := rundir.ParseBrief("Follow the brief at "+pathA2, []string{"T-1"}, fixedSlots("reviewer", "reviewer-task"))
	require.True(t, ok)
	assert.Equal(t, rundir.Launch{
		Brief:   "tasks/T-1/briefs/review/12.2-reviewer-task-opus high",
		Task:    "T-1",
		Step:    "review",
		Slot:    "reviewer-task",
		Model:   "opus high",
		Round:   12,
		Attempt: 2,
	}, launch2)
}

func TestParseBriefDoesNotConfuseSlotOrModelEndingInAttemptLikeSuffix(t *testing.T) {
	root := runDir(t)
	path, err := rundir.Brief(root, "T-1", "review", 1, 1, "worker-a2", "model-a3")
	require.NoError(t, err)

	launch, ok := rundir.ParseBrief("Follow "+path, []string{"T-1"}, fixedSlots("worker-a2"))

	require.True(t, ok)
	assert.Equal(t, 1, launch.Round)
	assert.Equal(t, 1, launch.Attempt)
	assert.Equal(t, "worker-a2", launch.Slot)
	assert.Equal(t, "model-a3", launch.Model)
}

func TestParseBriefScopesSlotLookupToTaskAndStep(t *testing.T) {
	slotsFor := func(task, step string) []string {
		if task == "T-1" && step == "review" {
			return []string{"reviewer"}
		}
		if task == "T-1" && step == "audit" {
			return []string{"reviewer-opus"}
		}
		return nil
	}

	inReview, ok := rundir.ParseBrief("/r/.lgtm/tasks/T-1/briefs/review/1-reviewer-opus.md", []string{"T-1"}, slotsFor)
	require.True(t, ok)
	assert.Equal(t, "review", inReview.Step)
	assert.Equal(t, "reviewer", inReview.Slot)
	assert.Equal(t, "opus", inReview.Model)

	inAudit, ok := rundir.ParseBrief("/r/.lgtm/tasks/T-1/briefs/audit/1-reviewer-opus.md", []string{"T-1"}, slotsFor)
	require.True(t, ok)
	assert.Equal(t, "audit", inAudit.Step)
	assert.Equal(t, "reviewer-opus", inAudit.Slot)
	assert.Empty(t, inAudit.Model)
}

func TestParseBriefHandlesWindowsBackslashesAndStopsAtFirstMdExtension(t *testing.T) {
	launch, ok := rundir.ParseBrief(`Follow C:\repo\.lgtm\tasks\T-1\briefs\review\2.3-reviewer-task-opus high.md and notes.md.`,
		[]string{"T-1"}, fixedSlots("reviewer", "reviewer-task"))

	require.True(t, ok)
	assert.Equal(t, "tasks/T-1/briefs/review/2.3-reviewer-task-opus high", strings.ReplaceAll(launch.Brief, `\`, "/"))
	assert.Equal(t, "review", launch.Step)
	assert.Equal(t, "reviewer-task", launch.Slot)
	assert.Equal(t, "opus high", launch.Model)
	assert.Equal(t, 2, launch.Round)
	assert.Equal(t, 3, launch.Attempt)
}

func TestParseBriefExtractsHelperBriefsUnderParentScopedHelpersSubdir(t *testing.T) {
	slotsFor := fixedSlots("developer", "writer", "helper-writer")

	singleParent, ok := rundir.ParseBrief(
		"Follow the brief at /r/.lgtm/tasks/T-1/briefs/review/helpers/task-check/1-helper-writer.md",
		[]string{"T-1"}, slotsFor,
	)
	require.True(t, ok)
	assert.Equal(t, rundir.Launch{
		Brief:   "tasks/T-1/briefs/review/helpers/task-check/1-helper-writer",
		Task:    "T-1",
		Step:    "review",
		Slot:    "helper-writer",
		Model:   "",
		Round:   1,
		Attempt: 1,
	}, singleParent)

	multiParent, ok := rundir.ParseBrief(
		"Follow the brief at /r/.lgtm/tasks/T-1/briefs/work/helpers/developer-A/1-writer.md",
		[]string{"T-1"}, slotsFor,
	)
	require.True(t, ok)
	assert.Equal(t, rundir.Launch{
		Brief:   "tasks/T-1/briefs/work/helpers/developer-A/1-writer",
		Task:    "T-1",
		Step:    "work",
		Slot:    "writer",
		Model:   "",
		Round:   1,
		Attempt: 1,
	}, multiParent)

	multiHelperAttempt, ok := rundir.ParseBrief(
		`Follow C:\repo\.lgtm\tasks\T-1\briefs\work\helpers\developer-C\2.3-writer-W1.md`,
		[]string{"T-1"}, slotsFor,
	)
	require.True(t, ok)
	assert.Equal(t, rundir.Launch{
		Brief:   "tasks/T-1/briefs/work/helpers/developer-C/2.3-writer-W1",
		Task:    "T-1",
		Step:    "work",
		Slot:    "writer",
		Model:   "W1",
		Round:   2,
		Attempt: 3,
	}, multiHelperAttempt)
}

func TestParseBriefStillReadsLegacyBriefForm(t *testing.T) {
	launch, ok := rundir.ParseBrief("Follow the brief at /r/.lgtm/briefs/T-1-reviewer-task-opus high-2.md", []string{"T-1", "T"}, fixedSlots("reviewer", "reviewer-task"))
	require.True(t, ok)
	assert.Equal(t, "briefs/T-1-reviewer-task-opus high-2", launch.Brief)
	assert.Equal(t, "T-1", launch.Task)
	assert.Empty(t, launch.Step)
	assert.Equal(t, "reviewer-task", launch.Slot)
	assert.Equal(t, "opus high", launch.Model)
	assert.Equal(t, 2, launch.Round)
	assert.Equal(t, 1, launch.Attempt)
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
		_, ok := rundir.ParseBrief(text, []string{"T-1"}, fixedSlots("architect"))
		assert.False(t, ok, text)
	}
}

func TestWorkflowsIsTheWorkflowsFolderOfTheRunDirectory(t *testing.T) {
	assert.Equal(t, filepath.Join("/m", ".lgtm", "workflows"), rundir.Workflows(rundir.Root("/m")))
}

func TestInitMakesGitIgnoreEverythingButTheWorkflows(t *testing.T) {
	main := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = main
		cmd.Env = append(repo.CleanGitEnv(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return string(out)
	}
	git("init", "-q")
	require.NoError(t, rundir.Init(rundir.Root(main)))
	for _, file := range []string{"workflows/task.js", "workflows/lib/roles.js", "tasks/T-1/briefs/work/1-dev.md", "anything-else"} {
		touch(t, filepath.Join(rundir.Root(main), filepath.FromSlash(file)))
	}

	tracked := strings.Fields(git("ls-files", "--others", "--exclude-standard"))

	assert.ElementsMatch(t, []string{".lgtm/.gitignore", ".lgtm/workflows/task.js", ".lgtm/workflows/lib/roles.js"}, tracked)
}

func TestInitLeavesAnExistingGitignoreByteIdentical(t *testing.T) {
	root := runDir(t)
	require.NoError(t, os.MkdirAll(root, 0o755))
	mine := []byte("# my rules\n*.log\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), mine, 0o644))

	require.NoError(t, rundir.Init(root))

	body, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	require.NoError(t, err)
	assert.Equal(t, mine, body)
	require.NoError(t, rundir.Init(root), "a second call is not an error")
}

func TestCommandPathNamesTheStepRoundAndIndexOfTheCommandOutput(t *testing.T) {
	root := runDir(t)

	path, err := rundir.Command(root, "T-1", "build", 2, 3)

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "tasks", "T-1", "commands", "build", "2-3.yaml"), path)

	for _, bad := range []string{"", ".", "..", "a/b", "-h"} {
		_, err = rundir.Command(root, bad, "build", 1, 1)
		assert.Error(t, err, "id %q", bad)
		_, err = rundir.Command(root, "T-1", bad, 1, 1)
		assert.Error(t, err, "step %q", bad)
	}
	_, err = rundir.Command(root, "T-1", "build", 0, 1)
	assert.Error(t, err, "round 0")
}

func TestTheFileOfACommandIsCreatedWithItsFoldersAndFilledOnlyWhileItIsThere(t *testing.T) {
	root := runDir(t)
	path, err := rundir.Command(root, "T-1", "build", 1, 1)
	require.NoError(t, err)

	require.NoError(t, rundir.CreateCommand(path, []byte("exit-code: 3\n")))
	require.NoError(t, rundir.CreateCommand(path, []byte("exit-code: 2\n")), "a retry of the same round overwrites")
	require.NoError(t, rundir.FillCommand(path, []byte("exit-code: 0\n")))

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "exit-code: 0\n", string(body))

	require.NoError(t, rundir.Remove(root, "T-1"))
	require.Error(t, rundir.FillCommand(path, []byte("exit-code: 0\n")))
	assert.NoFileExists(t, path)
}

func TestWriteStaysInTheRunDirectory(t *testing.T) {
	root := runDir(t)
	for _, path := range []string{"", filepath.Join(filepath.Dir(root), "answer.md"), filepath.Join(root, "answer.txt")} {
		assert.Error(t, rundir.Write(root, path, []byte("DONE\n"), nil), path)
	}
}

func TestFileModelReadsTheModelOutOfALaunchFileName(t *testing.T) {
	for _, tc := range []struct {
		path, model string
		ok          bool
	}{
		{"/run/briefs/work/1-dev.md", "", true},
		{`C:\run\briefs\work\1.2-dev-opus high.md`, "opus high", true},
		{"/run/briefs/work/1-dev-x.md", "x", true},
		{"/run/briefs/work/1-review.md", "", false},
		{"/run/briefs/work/dev.md", "", false},
		{"", "", false},
	} {
		model, ok := rundir.FileModel(tc.path, "dev")
		assert.Equal(t, tc.ok, ok, tc.path)
		if ok {
			assert.Equal(t, tc.model, model, tc.path)
		}
	}
}
