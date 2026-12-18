package main_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/store"
)

var lgtm string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lgtm-bin-")
	if err != nil {
		panic(err)
	}
	lgtm = filepath.Join(dir, "lgtm")
	if runtime.GOOS == "windows" {
		lgtm += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", lgtm, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	repo     string
	home     string
	config   string
	data     string
	prices   string
	skills   string
	cmd      func(dir string, args ...string) *exec.Cmd
	run      func(dir string, args ...string) (string, error)
	runSplit func(dir string, args ...string) (stdout, stderr string, err error)
}

func workspace(t *testing.T, repoYAML, localYAML string) env {
	t.Helper()
	return workspaceWithPersonal(t, repoYAML, localYAML, "")
}

func workspaceWithPersonal(t *testing.T, repoYAML, localYAML, personalOverride string) env {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	runGit(t, dir, "init", "-q", "-b", "main")
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)
	prices := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(prices, []byte(`{"m": {"litellm_provider": "anthropic", "mode": "chat"}}`), 0o644))

	baseRepo := "prices: " + strconv.Quote(prices) + "\n" + repoYAML
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.yaml"), []byte(baseRepo), 0o644))

	home, data, cache := t.TempDir(), t.TempDir(), t.TempDir()
	config := t.TempDir()
	if runtime.GOOS == "darwin" {
		config = filepath.Join(home, "Library", "Application Support")
	}
	personal := personalOverride
	if personal == "" {
		personal = "models:\n  default: [m]\nskill-dirs: [" + strconv.Quote(skills) + "]\n"
	}
	require.NoError(t, os.MkdirAll(filepath.Join(config, "lgtm"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(config, "lgtm", "lgtm.yaml"), []byte(personal), 0o644))

	if localYAML != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.local.yaml"), []byte(localYAML), 0o644))
	}

	makeEnv := func() []string {
		return append(repo.CleanGitEnv(os.Environ()),
			"HOME="+home,
			"USERPROFILE="+home,
			"XDG_CONFIG_HOME="+config,
			"APPDATA="+config,
			"XDG_DATA_HOME="+data,
			"LOCALAPPDATA="+data,
			"XDG_CACHE_HOME="+cache,
		)
	}

	return env{
		repo:   dir,
		home:   home,
		config: config,
		data:   data,
		prices: prices,
		skills: skills,
		cmd: func(workdir string, args ...string) *exec.Cmd {
			cmd := exec.Command(lgtm, args...)
			cmd.Dir = workdir
			cmd.Env = makeEnv()
			return cmd
		},
		run: func(workdir string, args ...string) (string, error) {
			cmd := exec.Command(lgtm, args...)
			cmd.Dir = workdir
			cmd.Env = makeEnv()
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
		runSplit: func(workdir string, args ...string) (string, string, error) {
			cmd := exec.Command(lgtm, args...)
			cmd.Dir = workdir
			cmd.Env = makeEnv()
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()
			return stdout.String(), stderr.String(), err
		},
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(repo.CleanGitEnv(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimRight(string(out), "\r\n")
}

func buildTestCmd(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	const code = `package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	out := flag.String("out", "", "")
	errOut := flag.String("err", "", "")
	code := flag.Int("exit", 0, "")
	flag.Parse()
	if *out != "" {
		fmt.Fprint(os.Stdout, *out)
	}
	if *errOut != "" {
		fmt.Fprint(os.Stderr, *errOut)
	}
	os.Exit(*code)
}
`
	require.NoError(t, os.WriteFile(src, []byte(code), 0o644))
	bin := filepath.Join(dir, "testcmd")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput()
	require.NoError(t, err, string(out))
	return bin
}

func writeWorkflow(t *testing.T, dir, name, src string) string {
	t.Helper()
	path := filepath.Join(dir, "lgtm", "workflows", name+".js")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	return path
}

func writeAnswerFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "answer.md")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return path
}

type parsedCommandLog struct {
	Program  string   `yaml:"program"`
	Args     []string `yaml:"args"`
	Cwd      string   `yaml:"cwd"`
	Stdout   string   `yaml:"stdout"`
	Stderr   string   `yaml:"stderr"`
	ExitCode *int     `yaml:"exit-code"`
}

type parsedCodeStep struct {
	Step     string             `yaml:"step"`
	Commands []parsedCommandLog `yaml:"commands"`
	Outcome  string             `yaml:"outcome"`
	Reroute  string             `yaml:"reroute"`
	Error    string             `yaml:"error"`
}

type parsedHelper struct {
	Slot  string `yaml:"slot"`
	Role  string `yaml:"role"`
	Model string `yaml:"model"`
	Brief string `yaml:"brief"`
	Held  string `yaml:"held"`
}

type parsedLaunch struct {
	Slot      string         `yaml:"slot"`
	Role      string         `yaml:"role"`
	Model     string         `yaml:"model"`
	Say       []string       `yaml:"say"`
	Keep      bool           `yaml:"keep"`
	Continues string         `yaml:"continues"`
	Brief     string         `yaml:"brief"`
	Answer    string         `yaml:"answer"`
	Attempt   int            `yaml:"attempt"`
	Status    string         `yaml:"status"`
	Outcome   string         `yaml:"outcome"`
	Reason    string         `yaml:"reason"`
	Held      string         `yaml:"held"`
	Helpers   []parsedHelper `yaml:"helpers"`
}

type parsedReroute struct {
	Workflow string              `yaml:"workflow"`
	Answers  map[string][]string `yaml:"answers"`
	TaskFile string              `yaml:"task-file"`
}

type parsedTaskView struct {
	Task           string              `yaml:"task"`
	Workflow       string              `yaml:"workflow"`
	WorkflowFile   string              `yaml:"workflow-file"`
	WorkflowDigest string              `yaml:"workflow-digest"`
	SDKVersion     int                 `yaml:"sdk-version"`
	Reason         string              `yaml:"reason"`
	Step           string              `yaml:"step"`
	Round          int                 `yaml:"round"`
	Kind           string              `yaml:"kind"`
	Answers        map[string][]string `yaml:"answers"`
	Launches       []parsedLaunch      `yaml:"launches"`
	CodeSteps      []parsedCodeStep    `yaml:"code-steps"`
	Reroute        *parsedReroute      `yaml:"reroute"`
	RanOut         []string            `yaml:"ran-out"`
	Loops          []string            `yaml:"loops"`
	Error          string              `yaml:"error"`
}

func TestTaskLifecycleCreateReportRelaunchAdvanceSnapshotOwnerGateAndReroute(t *testing.T) {
	w := workspace(t, "", "")
	wfPath := writeWorkflow(t, w.repo, "demo", `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const dev = new Role("dev", (b) => b.say("dev role instruction"));
exports.description = "Demo agent and owner workflow";
exports.workflow = () => {
  const sm = new StateMachine("demo");
  sm.addState("work", new State(
    dev.task((b, task) => b.say("work on " + task.id + " (" + task.reason + ")"))
      .addOutcome("DONE", "work complete")
      .addOutcome(REROUTED, "needs another workflow")
  ));
  sm.addState("gate", State.owner("approve work")
    .addOutcome("PASS", "ship it")
    .addOutcome("RETRY", "do it again")
  );
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("work");
  sm.addTransition("work", "gate", "DONE");
  sm.addTransition("work", REROUTED, REROUTED);
  sm.addTransition("gate", "done", "PASS");
  sm.addTransition("gate", "work", "RETRY");
  return sm;
};
`)
	writeWorkflow(t, w.repo, "hotfix", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Fast hotfix workflow";
exports.workflow = () => {
  const sm = new StateMachine("hotfix");
  sm.addState("fix", new State(dev.task("fix").addOutcome("DONE", "fixed")));
  sm.addExit("done");
  sm.setStartState("fix");
  sm.addTransition("fix", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "workflow", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "demo")
	assert.Contains(t, out, "Demo agent and owner workflow")
	assert.Contains(t, out, "hotfix")

	out, err = w.run(w.repo, "run", "start")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "demo", "--reason", "implement feature")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow: demo")
	assert.Contains(t, out, "reason: implement feature")
	assert.Contains(t, out, "step: work")
	assert.Contains(t, out, "work on T-1 (implement feature)")

	// Overwrite workflow on disk after task creation to verify snapshot isolation.
	require.NoError(t, os.WriteFile(wfPath, []byte(`throw new Error("edited after create");`), 0o644))

	out, err = w.run(w.repo, "task", "show", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "work on T-1 (implement feature)")

	out, err = w.run(w.repo, "task", "list")
	require.NoError(t, err, out)
	var listed []map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &listed), out)
	require.Len(t, listed, 1)
	assert.Equal(t, "T-1", listed[0]["task"])
	assert.Equal(t, "demo", listed[0]["workflow"])
	assert.Equal(t, "implement feature", listed[0]["reason"])

	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.Error(t, err)
	assert.Contains(t, out, "not reported")
	assert.Contains(t, out, "dev")

	ans1 := writeAnswerFile(t, "first attempt\n")
	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "BOGUS", "--file", ans1)
	require.Error(t, err)
	assert.Contains(t, out, "DONE")
	assert.Contains(t, out, "rerouted")

	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "rerouted", "--workflow", "no-such-wf", "--file", ans1)
	require.Error(t, err, out)

	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "CANNOT", "--file", ans1)
	require.Error(t, err)
	assert.Contains(t, out, "reason")

	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "CANNOT", "--reason", "blocked on fixture", "--file", ans1)
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.Error(t, err)
	assert.Contains(t, out, "blocked on fixture")
	showOut, err := w.run(w.repo, "task", "show", "T-1")
	require.NoError(t, err, showOut)
	assert.Contains(t, showOut, "step: work")

	out, err = w.run(w.repo, "task", "relaunch", "T-1", "dev")
	require.NoError(t, err, out)
	assert.Contains(t, out, "1.2-dev")

	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "DONE", "--file", ans1)
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "advance", "T-1", "DONE")
	require.Error(t, err)
	assert.Contains(t, out, "no event")
	showOut, err = w.run(w.repo, "task", "show", "T-1")
	require.NoError(t, err, showOut)
	assert.Contains(t, showOut, "step: work")

	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	var gateView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &gateView), out)
	assert.Equal(t, "gate", gateView.Step)
	assert.Equal(t, "owner", gateView.Kind)

	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.Error(t, err)
	assert.Contains(t, out, "PASS")
	assert.Contains(t, out, "RETRY")

	out, err = w.run(w.repo, "task", "advance", "T-1", "NOPE")
	require.Error(t, err)
	assert.Contains(t, out, "PASS")
	assert.Contains(t, out, "RETRY")

	out, err = w.run(w.repo, "task", "advance", "T-1", "RETRY")
	require.NoError(t, err, out)
	var retryView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &retryView), out)
	assert.Equal(t, "work", retryView.Step)
	assert.Equal(t, 2, retryView.Round)

	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "DONE", "--file", ans1)
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "relaunch", "T-1", "dev")
	require.NoError(t, err, out)
	assert.Contains(t, out, "2.2-dev")

	ans2 := writeAnswerFile(t, "needs hotfix instead\n")
	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "rerouted", "--workflow", "hotfix", "--file", ans2)
	require.NoError(t, err, out)

	stdout, stderr, err := w.runSplit(w.repo, "task", "advance", "T-1")
	require.NoError(t, err, stdout+stderr)
	var rrView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &rrView), stdout)
	assert.Equal(t, "rerouted", rrView.Step)
	require.NotNil(t, rrView.Reroute)
	assert.Equal(t, "hotfix", rrView.Reroute.Workflow)
	var workBases []string
	for _, p := range rrView.Reroute.Answers["work"] {
		workBases = append(workBases, filepath.Base(p))
	}
	assert.Equal(t, []string{"1.2-dev.md", "2.2-dev.md"}, workBases, "reroute.answers carries active attempts only and omits superseded 2-dev.md")

	out, err = w.run(w.repo, "workflow", "draw", "--task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "flowchart")
}

func TestLiveModelsRelaunchPathPreservationModelUpdateAndConcurrentReports(t *testing.T) {
	wfSrc := `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Live models test";
exports.workflow = () => {
  const sm = new StateMachine("live");
  sm.addState("work", new State(
    dev.task((b, task) => b.say("work on " + task.id)).addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`

	t.Run("mutating models in lgtm.local.yaml updates task show and waits for added model", func(t *testing.T) {
		w := workspace(t, "", "models:\n  dev: [m1]\n")
		wfPath := writeWorkflow(t, w.repo, "live", wfSrc)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "live", "--reason", "live models")
		require.NoError(t, err, out)
		require.NoError(t, os.WriteFile(wfPath, []byte(`throw new Error("must stay snapshotted");`), 0o644))

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("models:\n  dev: [m1, m2]\n"), 0o644))
		stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-1")
		require.NoError(t, err, stdout+stderr)
		var view parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &view), stdout)
		require.Len(t, view.Launches, 2)
		assert.ElementsMatch(t, []string{"m1", "m2"}, []string{view.Launches[0].Model, view.Launches[1].Model})
		assert.Contains(t, view.Launches[0].Say, "work on T-1")
		assert.Contains(t, view.Launches[1].Say, "work on T-1")

		out, err = w.run(w.repo, "task", "report", "T-1", "dev", "DONE", "--model", "m1", "--file", writeAnswerFile(t, "m1\n"))
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-1")
		require.Error(t, err)
		assert.Contains(t, out, "m2")
	})

	t.Run("expanding 1-to-2 models between relaunch and report writes to open row AnswerPath", func(t *testing.T) {
		w := workspace(t, "", "models:\n  dev: [m1]\n")
		writeWorkflow(t, w.repo, "live", wfSrc)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-2", "--workflow", "live", "--reason", "expand")
		require.NoError(t, err, out)

		att1 := filepath.Join(t.TempDir(), "spec.txt")
		require.NoError(t, os.WriteFile(att1, []byte("attach-v1"), 0o644))
		stdout, stderr, err := w.runSplit(w.repo, "task", "report", "T-2", "dev", "DONE", "--file", writeAnswerFile(t, "first\n"), "--attach", att1)
		require.NoError(t, err, stdout+stderr)
		var rep1 map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rep1), stdout)
		ans1Path, _ := rep1["answer"].(string)
		require.NotEmpty(t, ans1Path)

		stdout, stderr, err = w.runSplit(w.repo, "task", "relaunch", "T-2", "dev")
		require.NoError(t, err, stdout+stderr)
		var rel parsedLaunch
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rel), stdout)
		require.NotEmpty(t, rel.Answer)
		assert.Contains(t, rel.Answer, "1.2-dev.md")

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("models:\n  dev: [m1, m2]\n"), 0o644))
		att2 := filepath.Join(t.TempDir(), "spec.txt")
		require.NoError(t, os.WriteFile(att2, []byte("attach-v2"), 0o644))
		stdout, stderr, err = w.runSplit(w.repo, "task", "report", "T-2", "dev", "DONE", "--model", "m1", "--file", writeAnswerFile(t, "second\n"), "--attach", att2)
		require.NoError(t, err, stdout+stderr)
		var rep map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rep), stdout)
		assert.Equal(t, rel.Answer, rep["answer"], "report must write to the open relaunch row's stored AnswerPath")

		got2, err := os.ReadFile(rel.Answer)
		require.NoError(t, err)
		assert.Equal(t, "second\n", string(got2))
		gotAtt2, err := os.ReadFile(filepath.Join(strings.TrimSuffix(rel.Answer, ".md"), "spec.txt"))
		require.NoError(t, err)
		assert.Equal(t, "attach-v2", string(gotAtt2))

		got1, err := os.ReadFile(ans1Path)
		require.NoError(t, err)
		assert.Equal(t, "first\n", string(got1), "attempt 1 answer must remain untouched")
		gotAtt1, err := os.ReadFile(filepath.Join(strings.TrimSuffix(ans1Path, ".md"), "spec.txt"))
		require.NoError(t, err)
		assert.Equal(t, "attach-v1", string(gotAtt1), "attempt 1 attachment must remain untouched")
	})

	t.Run("switching 1-to-1 model between relaunch and report updates stored Model", func(t *testing.T) {
		w := workspace(t, "", "models:\n  dev: [m1]\n")
		writeWorkflow(t, w.repo, "live", wfSrc)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-3", "--workflow", "live", "--reason", "switch")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-3", "dev", "DONE", "--file", writeAnswerFile(t, "first\n"))
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "relaunch", "T-3", "dev")
		require.NoError(t, err, out)

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("models:\n  dev: [m2]\n"), 0o644))
		out, err = w.run(w.repo, "task", "report", "T-3", "dev", "DONE", "--file", writeAnswerFile(t, "by m2\n"))
		require.NoError(t, err, out)

		// Expanding to [m1, m2] matches reports by exact stored Model, exposing whether m2 was persisted.
		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("models:\n  dev: [m1, m2]\n"), 0o644))
		stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-3")
		require.NoError(t, err, stdout+stderr)
		var view parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &view), stdout)
		byModel := map[string]parsedLaunch{}
		for _, l := range view.Launches {
			byModel[l.Model] = l
		}
		assert.Equal(t, "reported", byModel["m2"].Status, "stored Model on updated open row must match the live model m2 that reported")
		assert.Equal(t, "DONE", byModel["m2"].Outcome)
		assert.Equal(t, "pending", byModel["m1"].Status)
	})

	t.Run("two models of the same slot both report concurrently and advance cleanly", func(t *testing.T) {
		w := workspace(t, "", "models:\n  dev: [m1, m2]\n")
		writeWorkflow(t, w.repo, "live", wfSrc)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-MULTI", "--workflow", "live", "--reason", "two models")
		require.NoError(t, err, out)

		db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
		require.NoError(t, err)
		defer db.Close()
		runID, err := db.Run(w.repo)
		require.NoError(t, err)

		lockHeld := make(chan struct{})
		var lockHeldOnce sync.Once
		signalLockHeld := func() { lockHeldOnce.Do(func() { close(lockHeld) }) }
		var lockAcquired atomic.Bool
		releaseLock := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseLock) }) }
		defer release()

		errRelease := errors.New("release hold lock")
		lockDone := make(chan error, 1)
		var lockErr error
		var waitLockOnce sync.Once
		waitLock := func() {
			waitLockOnce.Do(func() {
				release()
				lockErr = <-lockDone
			})
		}
		go func() {
			defer signalLockHeld()
			lockDone <- db.Change(runID, store.Call{Time: time.Now(), Command: "hold", Task: "T-MULTI", Actor: store.ActorOrchestrator}, func(tx *store.Tx) error {
				lockAcquired.Store(true)
				signalLockHeld()
				<-releaseLock
				return errRelease
			})
		}()
		defer waitLock()
		<-lockHeld
		if !lockAcquired.Load() {
			waitLock()
			require.Failf(t, "hold lock transaction failed before acquiring write lock", "err=%v", lockErr)
		}

		type reportResult struct {
			out string
			err error
		}
		startReport := func(model, body string) <-chan reportResult {
			cmd := w.cmd(w.repo, "task", "report", "T-MULTI", "dev", "DONE", "--model", model, "--file", writeAnswerFile(t, body))
			var buf bytes.Buffer
			cmd.Stdout = &buf
			cmd.Stderr = &buf
			require.NoError(t, cmd.Start())
			ch := make(chan reportResult, 1)
			done := make(chan struct{})
			go func() {
				err := cmd.Wait()
				ch <- reportResult{out: buf.String(), err: err}
				close(done)
			}()
			t.Cleanup(func() {
				waitLock()
				select {
				case <-done:
				default:
					if cmd.Process != nil {
						_ = cmd.Process.Kill()
					}
					<-done
				}
			})
			return ch
		}

		res1Ch := startReport("m1", "answer m1\n")
		res2Ch := startReport("m2", "answer m2\n")

		// Hold the SQLite write lock briefly to give both subprocesses an opportunity to contend
		// on db.Change's BEGIN IMMEDIATE lock (deterministic serialization is verified in internal/store).
		select {
		case r := <-res1Ch:
			require.Failf(t, "m1 report exited while SQLite write lock was held", "err=%v out=%s", r.err, r.out)
		case r := <-res2Ch:
			require.Failf(t, "m2 report exited while SQLite write lock was held", "err=%v out=%s", r.err, r.out)
		case <-time.After(400 * time.Millisecond):
		}

		waitLock()
		require.ErrorIs(t, lockErr, errRelease)

		res1 := <-res1Ch
		res2 := <-res2Ch
		require.NoError(t, res1.err, res1.out)
		require.NoError(t, res2.err, res2.out)

		st, err := db.State(runID)
		require.NoError(t, err)
		reports := st.Tasks["T-MULTI"].Visits[0].Reports
		require.Len(t, reports, 2, "concurrent reports for m1 and m2 must both persist without overwriting seq 1")
		assert.Equal(t, []int{1, 2}, []int{reports[0].Seq, reports[1].Seq})
		assert.ElementsMatch(t, []string{"m1", "m2"}, []string{reports[0].Model, reports[1].Model})

		advOut, err := w.run(w.repo, "task", "advance", "T-MULTI")
		require.NoError(t, err, advOut)
		assert.Contains(t, advOut, "step: done")
	})

	t.Run("case-insensitive same-slot model switch assigns attempt 2 without overwriting prior answer or attachments", func(t *testing.T) {
		w := workspace(t, "", "models:\n  dev: [Opus, B]\n")
		writeWorkflow(t, w.repo, "live", wfSrc)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-CASE", "--workflow", "live", "--reason", "case switch")
		require.NoError(t, err, out)

		att1 := filepath.Join(t.TempDir(), "note.txt")
		require.NoError(t, os.WriteFile(att1, []byte("attach-Opus"), 0o644))
		stdout, stderr, err := w.runSplit(w.repo, "task", "report", "T-CASE", "dev", "DONE",
			"--model", "Opus", "--file", writeAnswerFile(t, "by Opus\n"), "--attach", att1)
		require.NoError(t, err, stdout+stderr)
		var rep1 map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rep1), stdout)
		ans1Path, _ := rep1["answer"].(string)
		require.NotEmpty(t, ans1Path)
		assert.Equal(t, "1-dev-Opus.md", filepath.Base(ans1Path))

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("models:\n  dev: [opus, B]\n"), 0o644))
		att2 := filepath.Join(t.TempDir(), "note.txt")
		require.NoError(t, os.WriteFile(att2, []byte("attach-opus"), 0o644))
		stdout, stderr, err = w.runSplit(w.repo, "task", "report", "T-CASE", "dev", "DONE",
			"--model", "opus", "--file", writeAnswerFile(t, "by opus\n"), "--attach", att2)
		require.NoError(t, err, stdout+stderr)
		var rep2 map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rep2), stdout)
		assert.Equal(t, 2, rep2["attempt"], "case-insensitive same-slot model switch must advance to attempt 2")
		ans2Path, _ := rep2["answer"].(string)
		require.NotEmpty(t, ans2Path)
		assert.Equal(t, "1.2-dev-opus.md", filepath.Base(ans2Path))

		got1, err := os.ReadFile(ans1Path)
		require.NoError(t, err)
		assert.Equal(t, "by Opus\n", string(got1), "Opus answer must remain untouched")
		gotAtt1, err := os.ReadFile(filepath.Join(strings.TrimSuffix(ans1Path, ".md"), "note.txt"))
		require.NoError(t, err)
		assert.Equal(t, "attach-Opus", string(gotAtt1), "Opus attachment must remain untouched")

		got2, err := os.ReadFile(ans2Path)
		require.NoError(t, err)
		assert.Equal(t, "by opus\n", string(got2))
		gotAtt2, err := os.ReadFile(filepath.Join(strings.TrimSuffix(ans2Path, ".md"), "note.txt"))
		require.NoError(t, err)
		assert.Equal(t, "attach-opus", string(gotAtt2))
	})
}

func TestCodeStepAdvancePrintsStructuredCommandsRollsBackAndReportsPostCodeError(t *testing.T) {
	helper := buildTestCmd(t)
	helperJS := strconv.Quote(helper)
	helperYAML := strconv.Quote(helper)

	t.Run("allowed code step prints structured stdout stderr exit-code and workflow metadata on success failure and post-code error", func(t *testing.T) {
		skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
		require.NoError(t, err)
		personal := "models:\n  dev: [m]\nskill-dirs: [" + strconv.Quote(skills) + "]\n"
		w := workspaceWithPersonal(t, "", "allowed-programs: ["+helperYAML+"]\n", personal)
		writeWorkflow(t, w.repo, "coded", `
const { StateMachine, State, Role } = require("lgtm");
const HELPER = `+helperJS+`;
const dev = new Role("dev");
const unconfigured = new Role("unconfigured");
exports.description = "Code step demo";
exports.workflow = () => {
  const sm = new StateMachine("coded");
  sm.addState("start", new State(
    dev.task("go")
      .addOutcome("OK", "ok")
      .addOutcome("FAIL", "trigger failing code")
      .addOutcome("MISSING_MODEL", "trigger post-code missing model")
  ));
  sm.addState("run_ok", State.code(async (task, sh) => {
    await sh.must(HELPER, ["-out", "hello from code step\n", "-err", "ok notice\n"]);
    return "PASSED";
  }).addOutcome("PASSED", "code passed"));
  sm.addState("run_fail", State.code(async (task, sh) => {
    await sh.must(HELPER, ["-out", "partial stdout\n", "-err", "bad news\n", "-exit", "4"]);
    return "PASSED";
  }).addOutcome("PASSED", "never"));
  sm.addState("run_to_missing", State.code(async (task, sh) => {
    await sh.must(HELPER, ["-out", "ran before model error\n"]);
    return "PASSED";
  }).addOutcome("PASSED", "go to unconfigured"));
  sm.addState("after_code", new State(unconfigured.task("next").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "run_ok", "OK");
  sm.addTransition("start", "run_fail", "FAIL");
  sm.addTransition("start", "run_to_missing", "MISSING_MODEL");
  sm.addTransition("run_ok", "done", "PASSED");
  sm.addTransition("run_fail", "done", "PASSED");
  sm.addTransition("run_to_missing", "after_code", "PASSED");
  sm.addTransition("after_code", "done", "DONE");
  return sm;
};
`)

		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		ans := writeAnswerFile(t, "go\n")

		out, err = w.run(w.repo, "task", "create", "T-FAIL", "--workflow", "coded", "--reason", "test failure rollback")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-FAIL", "dev", "FAIL", "--file", ans)
		require.NoError(t, err, out)
		stdout, stderr, err := w.runSplit(w.repo, "task", "advance", "T-FAIL")
		require.Error(t, err)
		var failView parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &failView), "stdout:\n%s\nstderr:\n%s", stdout, stderr)
		assert.True(t, strings.HasSuffix(filepath.ToSlash(failView.WorkflowFile), "coded.js"), failView.WorkflowFile)
		assert.NotEmpty(t, failView.WorkflowDigest)
		assert.Equal(t, 1, failView.SDKVersion)
		require.Len(t, failView.CodeSteps, 1)
		assert.Equal(t, "run_fail", failView.CodeSteps[0].Step)
		require.Len(t, failView.CodeSteps[0].Commands, 1)
		assert.Equal(t, helper, failView.CodeSteps[0].Commands[0].Program)
		assert.Equal(t, []string{"-out", "partial stdout\n", "-err", "bad news\n", "-exit", "4"}, failView.CodeSteps[0].Commands[0].Args)
		assert.Equal(t, "partial stdout", failView.CodeSteps[0].Commands[0].Stdout)
		assert.Equal(t, "bad news", failView.CodeSteps[0].Commands[0].Stderr)
		require.NotNil(t, failView.CodeSteps[0].Commands[0].ExitCode)
		assert.Equal(t, 4, *failView.CodeSteps[0].Commands[0].ExitCode)

		showOut, err := w.run(w.repo, "task", "show", "T-FAIL")
		require.NoError(t, err, showOut)
		assert.Contains(t, showOut, "step: start", "failed code step keeps task before the step")

		out, err = w.run(w.repo, "task", "create", "T-OK", "--workflow", "coded", "--reason", "test code step")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-OK", "dev", "OK", "--file", ans)
		require.NoError(t, err, out)
		stdout, stderr, err = w.runSplit(w.repo, "task", "advance", "T-OK")
		require.NoError(t, err, stdout+stderr)
		var okView parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &okView), stdout)
		assert.True(t, strings.HasSuffix(filepath.ToSlash(okView.WorkflowFile), "coded.js"), okView.WorkflowFile)
		assert.NotEmpty(t, okView.WorkflowDigest)
		assert.Equal(t, 1, okView.SDKVersion)
		assert.Equal(t, "done", okView.Step)
		require.Len(t, okView.CodeSteps, 1)
		assert.Equal(t, "run_ok", okView.CodeSteps[0].Step)
		assert.Equal(t, "PASSED", okView.CodeSteps[0].Outcome)
		require.Len(t, okView.CodeSteps[0].Commands, 1)
		assert.Equal(t, helper, okView.CodeSteps[0].Commands[0].Program)
		assert.Equal(t, []string{"-out", "hello from code step\n", "-err", "ok notice\n"}, okView.CodeSteps[0].Commands[0].Args)
		assert.Equal(t, "hello from code step", okView.CodeSteps[0].Commands[0].Stdout)
		assert.Equal(t, "ok notice", okView.CodeSteps[0].Commands[0].Stderr)
		require.NotNil(t, okView.CodeSteps[0].Commands[0].ExitCode)
		assert.Equal(t, 0, *okView.CodeSteps[0].Commands[0].ExitCode)

		out, err = w.run(w.repo, "task", "create", "T-NOMODEL", "--workflow", "coded", "--reason", "post-code error")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-NOMODEL", "dev", "MISSING_MODEL", "--file", ans)
		require.NoError(t, err, out)
		stdout, stderr, err = w.runSplit(w.repo, "task", "advance", "T-NOMODEL")
		require.Error(t, err)
		var postErrView parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &postErrView), "stdout:\n%s\nstderr:\n%s", stdout, stderr)
		assert.True(t, strings.HasSuffix(filepath.ToSlash(postErrView.WorkflowFile), "coded.js"), postErrView.WorkflowFile)
		assert.NotEmpty(t, postErrView.WorkflowDigest)
		assert.Equal(t, 1, postErrView.SDKVersion)
		require.Len(t, postErrView.CodeSteps, 1)
		require.Len(t, postErrView.CodeSteps[0].Commands, 1)
		assert.Equal(t, helper, postErrView.CodeSteps[0].Commands[0].Program)
		assert.Equal(t, []string{"-out", "ran before model error\n"}, postErrView.CodeSteps[0].Commands[0].Args)
		assert.Equal(t, "ran before model error", postErrView.CodeSteps[0].Commands[0].Stdout)
		require.NotNil(t, postErrView.CodeSteps[0].Commands[0].ExitCode)
		assert.Equal(t, 0, *postErrView.CodeSteps[0].Commands[0].ExitCode)
	})

	t.Run("program outside allowed-programs is refused naming program and key", func(t *testing.T) {
		w := workspace(t, "", "allowed-programs: [git]\n")
		writeWorkflow(t, w.repo, "blocked", `
const { StateMachine, State, Role } = require("lgtm");
const HELPER = `+helperJS+`;
const dev = new Role("dev");
exports.description = "Blocked code step";
exports.workflow = () => {
  const sm = new StateMachine("blocked");
  sm.addState("start", new State(dev.task("go").addOutcome("OK", "ok")));
  sm.addState("run", State.code(async (task, sh) => {
    await sh(HELPER, ["-out", "nope"]);
    return "DONE";
  }).addOutcome("DONE", "ok"));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "run", "OK");
  sm.addTransition("run", "done", "DONE");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "blocked", "--reason", "check block")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-1", "dev", "OK", "--file", writeAnswerFile(t, "ok\n"))
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-1")
		require.Error(t, err)
		assert.True(t, strings.Contains(out, helper) || strings.Contains(out, strconv.Quote(helper)),
			"error must name denied program %s:\n%s", helper, out)
		assert.Contains(t, out, "allowed-programs")
	})

	t.Run("allowed-programs in repository lgtm.yaml is refused", func(t *testing.T) {
		w := workspace(t, "allowed-programs: [git]\n", "")

		out, err := w.run(w.repo, "config")
		require.Error(t, err)
		assert.Contains(t, out, "lgtm.yaml")
		assert.Contains(t, out, "allowed-programs")
		assert.Contains(t, out, "personal")
		assert.Contains(t, out, "local")
	})
}

func TestCodeStepRerouteRefusesMissingOrBareReroutedWithoutEndingTask(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "coderoute", `
const { StateMachine, State, Role, reroute, REROUTED } = require("lgtm");
const dev = new Role("dev");
exports.description = "Code step reroute validation";
exports.workflow = () => {
  const sm = new StateMachine("coderoute");
  sm.addState("start", new State(
    dev.task("go")
      .addOutcome("MISSING", "reroute to nonexistent workflow")
      .addOutcome("BARE", "return bare rerouted string")
  ));
  sm.addState("code_missing", State.code(async () => reroute("missing")).addOutcome(REROUTED, "switch"));
  sm.addState("code_bare", State.code(async () => REROUTED).addOutcome(REROUTED, "switch"));
  sm.addExit(REROUTED);
  sm.setStartState("start");
  sm.addTransition("start", "code_missing", "MISSING");
  sm.addTransition("start", "code_bare", "BARE");
  sm.addTransition("code_missing", REROUTED, REROUTED);
  sm.addTransition("code_bare", REROUTED, REROUTED);
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	ans := writeAnswerFile(t, "go\n")

	for _, tc := range []struct{ id, outcome string }{
		{"T-MISS", "MISSING"},
		{"T-BARE", "BARE"},
	} {
		out, err = w.run(w.repo, "task", "create", tc.id, "--workflow", "coderoute", "--reason", "check reroute")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", tc.id, "dev", tc.outcome, "--file", ans)
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", tc.id)
		require.Error(t, err, "State.code %s must be refused: %s", tc.outcome, out)

		showOut, err := w.run(w.repo, "task", "show", tc.id)
		require.NoError(t, err, showOut)
		assert.Contains(t, showOut, "step: start", "refused State.code reroute must not end task %s", tc.id)
	}
}

func TestInGroupAndGroupExitLimitsExhaustThroughCLIAndPopulateRanOut(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "limits", `
const { StateMachine, State, Role, limit } = require("lgtm");
const dev = new Role("dev");
exports.description = "In-group and group-exit limits";
exports.workflow = () => {
  const g = new StateMachine("g");
  g.addState("work", new State(dev.task("try").addOutcome("RETRY", "again").addOutcome("DONE", "done")));
  g.addExit("ok");
  g.addExit("reset");
  g.setStartState("work");
  g.addTransition("work", "work", "RETRY", limit(1));
  g.addTransition("work", "reset", "RETRY");
  g.addTransition("work", "ok", "DONE");

  const sm = new StateMachine("limits");
  sm.addState("g", g);
  sm.addState("gate", State.owner("limits exhausted").addOutcome("PASS", "stop"));
  sm.addExit("done");
  sm.setStartState("g");
  sm.addTransition("g", "done", "ok");
  sm.addTransition("g", "g", "reset", limit(1));
  sm.addTransition("g", "gate", "reset");
  sm.addTransition("gate", "done", "PASS");
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-LIM", "--workflow", "limits", "--reason", "check limits")
	require.NoError(t, err, out)
	ans := writeAnswerFile(t, "retry\n")

	for wantRound := 2; wantRound <= 3; wantRound++ {
		out, err = w.run(w.repo, "task", "report", "T-LIM", "dev", "RETRY", "--file", ans)
		require.NoError(t, err, out)
		stdout, stderr, err := w.runSplit(w.repo, "task", "advance", "T-LIM")
		require.NoError(t, err, stdout+stderr)
		var v parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &v), stdout)
		assert.Equal(t, "work", v.Step)
		assert.Equal(t, wantRound, v.Round)
	}

	out, err = w.run(w.repo, "task", "report", "T-LIM", "dev", "RETRY", "--file", ans)
	require.NoError(t, err, out)
	stdout, stderr, err := w.runSplit(w.repo, "task", "advance", "T-LIM")
	require.NoError(t, err, stdout+stderr)
	var gate parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &gate), stdout)
	assert.Equal(t, "gate", gate.Step, "third RETRY must exhaust both limits and enter owner fallback")
	assert.Equal(t, "owner", gate.Kind)
	assert.NotEmpty(t, gate.RanOut, "owner gate reached after exhausting limits must populate ran-out")
	assert.Len(t, gate.Loops, 2, "both limited transitions must be tracked separately")
}

func TestTrackedLocalSettingsRefusesAllowedProgramsWhileUntrackedAllowsIt(t *testing.T) {
	w := workspace(t, "", "allowed-programs: [git]\n")
	runGit(t, w.repo, "add", "lgtm.yaml", "lgtm.local.yaml")
	runGit(t, w.repo, "commit", "-q", "-m", "track local settings")

	out, err := w.run(w.repo, "config")
	require.Error(t, err, "git-tracked lgtm.local.yaml must not authorize allowed-programs:\n%s", out)
	assert.Contains(t, out, "lgtm.local.yaml")
	assert.Contains(t, out, "allowed-programs")

	runGit(t, w.repo, "rm", "--cached", "-q", "lgtm.local.yaml")
	runGit(t, w.repo, "commit", "-q", "-m", "untrack local settings")

	out, err = w.run(w.repo, "config")
	require.NoError(t, err, out)
	assert.Contains(t, out, "allowed-programs")
	assert.Contains(t, out, "git")

	require.NoError(t, os.WriteFile(filepath.Join(w.repo, ".git", "index"), []byte("corrupt-git-index"), 0o644))
	out, err = w.run(w.repo, "config")
	require.Error(t, err, "corrupt git index must fail closed and refuse allowed-programs from lgtm.local.yaml:\n%s", out)
	assert.Contains(t, out, "lgtm.local.yaml")
	assert.Contains(t, out, "allowed-programs")
}

func TestTaskReportRefusesCrossSlotFilenameCollisionBeforeOverwriting(t *testing.T) {
	w := workspace(t, "", "models:\n  default: [x]\n")
	writeWorkflow(t, w.repo, "col", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Cross-slot filename collision";
exports.workflow = () => {
  const sm = new StateMachine("col");
  sm.addState("work", new State(
    dev.task("slot dev").as("dev").addOutcome("DONE", "done"),
    dev.task("slot dev-x").as("dev-x").addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-COL", "--workflow", "col", "--reason", "collision")
	require.NoError(t, err, out)

	att1 := filepath.Join(t.TempDir(), "note.txt")
	require.NoError(t, os.WriteFile(att1, []byte("dev-x attachment"), 0o644))
	stdout, stderr, err := w.runSplit(w.repo, "task", "report", "T-COL", "dev-x", "DONE",
		"--file", writeAnswerFile(t, "from dev-x\n"), "--attach", att1)
	require.NoError(t, err, stdout+stderr)
	var rep1 map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &rep1), stdout)
	devXPath, _ := rep1["answer"].(string)
	require.NotEmpty(t, devXPath)
	assert.Equal(t, "1-dev-x.md", filepath.Base(devXPath))

	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
		"models:\n  default: [x]\n  work/dev: [x, y]\n  work/dev-x: [x]\n",
	), 0o644))

	att2 := filepath.Join(t.TempDir(), "note.txt")
	require.NoError(t, os.WriteFile(att2, []byte("overwrite attempt"), 0o644))
	out, err = w.run(w.repo, "task", "report", "T-COL", "dev", "DONE",
		"--model", "x", "--file", writeAnswerFile(t, "from dev\n"), "--attach", att2)
	require.Error(t, err, "dev --model x must be refused when it collides with 1-dev-x.md:\n%s", out)

	gotAns, err := os.ReadFile(devXPath)
	require.NoError(t, err)
	assert.Equal(t, "from dev-x\n", string(gotAns), "colliding report must not overwrite 1-dev-x.md")
	gotAtt, err := os.ReadFile(filepath.Join(strings.TrimSuffix(devXPath, ".md"), "note.txt"))
	require.NoError(t, err)
	assert.Equal(t, "dev-x attachment", string(gotAtt), "colliding report must not overwrite 1-dev-x attachments")
}

func TestRerouteToBrokenWorkflowIsRefusedWithoutEndingTask(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "broken", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Broken target workflow";
exports.workflow = () => {
  const sm = new StateMachine("broken");
  sm.addState("a", new State(dev.task("a").addOutcome("DONE", "done")));
  sm.addState("orphan", new State(dev.task("orphan").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("orphan", "done", "DONE");
  return sm;
};
`)
	writeWorkflow(t, w.repo, "src", `
const { StateMachine, State, Role, reroute, REROUTED } = require("lgtm");
const dev = new Role("dev");
exports.description = "Source workflow";
exports.workflow = () => {
  const sm = new StateMachine("src");
  sm.addState("start", new State(
    dev.task("go")
      .addOutcome("CODE", "reroute via code")
      .addOutcome(REROUTED, "reroute directly")
  ));
  sm.addState("code_rr", State.code(async () => reroute("broken")).addOutcome(REROUTED, "switch"));
  sm.addExit(REROUTED);
  sm.setStartState("start");
  sm.addTransition("start", "code_rr", "CODE");
  sm.addTransition("start", REROUTED, REROUTED);
  sm.addTransition("code_rr", REROUTED, REROUTED);
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	ans := writeAnswerFile(t, "go\n")

	t.Run("agent rerouted to broken workflow", func(t *testing.T) {
		out, err := w.run(w.repo, "task", "create", "T-RR-AGENT", "--workflow", "src", "--reason", "agent reroute")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-RR-AGENT", "dev", "rerouted", "--workflow", "broken", "--file", ans)
		if err == nil {
			out, err = w.run(w.repo, "task", "advance", "T-RR-AGENT")
		}
		require.Error(t, err, "rerouted targeting a broken workflow must be refused:\n%s", out)
		showOut, err := w.run(w.repo, "task", "show", "T-RR-AGENT")
		require.NoError(t, err, showOut)
		assert.Contains(t, showOut, "step: start")
	})

	t.Run("code step reroute to broken workflow", func(t *testing.T) {
		out, err := w.run(w.repo, "task", "create", "T-RR-CODE", "--workflow", "src", "--reason", "code reroute")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-RR-CODE", "dev", "CODE", "--file", ans)
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-RR-CODE")
		require.Error(t, err, "State.code reroute targeting a broken workflow must be refused:\n%s", out)
		showOut, err := w.run(w.repo, "task", "show", "T-RR-CODE")
		require.NoError(t, err, showOut)
		assert.Contains(t, showOut, "step: start")
	})
}

func TestTaskAdvanceAllowsNonExitOwnerStepNamedRerouted(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "named-rr", `
const { StateMachine, State } = require("lgtm");
exports.description = "Non-exit owner step named rerouted";
exports.workflow = () => {
  const sm = new StateMachine("named-rr");
  sm.addState("start", State.owner("begin").addOutcome("GO", "continue"));
  sm.addState("rerouted", State.owner("second owner step").addOutcome("END", "finish"));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "rerouted", "GO");
  sm.addTransition("rerouted", "done", "END");
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-RR-STEP", "--workflow", "named-rr", "--reason", "step named rerouted")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "advance", "T-RR-STEP", "GO")
	require.NoError(t, err, "advancing into a non-exit owner step named rerouted must not require a reroute workflow:\n%s", out)
	var stepView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &stepView), out)
	assert.Equal(t, "rerouted", stepView.Step)
	assert.Nil(t, stepView.Reroute)

	out, err = w.run(w.repo, "task", "advance", "T-RR-STEP", "END")
	require.NoError(t, err, out)
	var doneView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &doneView), out)
	assert.Equal(t, "done", doneView.Step)
	assert.Nil(t, doneView.Reroute)
}

func TestTaskShowCachesEntryInstructionsAdvanceRefusesFalsePredicateAndLiveContinuesAndLimitsWork(t *testing.T) {
	t.Run("task show keeps entry instructions on repeat calls while round 2 recomputes them", func(t *testing.T) {
		w := workspace(t, "", "")
		writeWorkflow(t, w.repo, "cached", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Entry instruction caching";
exports.workflow = () => {
  const sm = new StateMachine("cached");
  sm.addState("work", new State(
    dev.task((b, task) => b.say("answers-seen=" + task.answers("work").length))
      .addOutcome("RETRY", "again")
      .addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "work", "RETRY");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-CACHE", "--workflow", "cached", "--reason", "cache")
		require.NoError(t, err, out)
		assert.Contains(t, out, "answers-seen=0")

		out, err = w.run(w.repo, "task", "report", "T-CACHE", "dev", "RETRY", "--file", writeAnswerFile(t, "r1\n"))
		require.NoError(t, err, out)

		stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-CACHE")
		require.NoError(t, err, stdout+stderr)
		var v1 parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &v1), stdout)
		require.Len(t, v1.Launches, 1)
		assert.Equal(t, []string{"answers-seen=0"}, v1.Launches[0].Say,
			"task show must print stored entry instructions instead of re-running instruction functions")

		stdout, stderr, err = w.runSplit(w.repo, "task", "advance", "T-CACHE")
		require.NoError(t, err, stdout+stderr)
		var v2 parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &v2), stdout)
		assert.Equal(t, 2, v2.Round)
		require.Len(t, v2.Launches, 1)
		assert.Equal(t, []string{"answers-seen=1"}, v2.Launches[0].Say,
			"entering round 2 must compute fresh instructions seeing round 1's answer")
	})

	t.Run("task advance refuses when all launches reported but condition is false and preserves state", func(t *testing.T) {
		w := workspace(t, "", "")
		writeWorkflow(t, w.repo, "falsecond", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Guarded transition false at runtime";
exports.workflow = () => {
  const sm = new StateMachine("falsecond");
  sm.addState("work", new State(dev.task("go").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE", (task) => task.get("ready") === "1");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-FALSE", "--workflow", "falsecond", "--reason", "guard false")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-FALSE", "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
		require.NoError(t, err, out)

		out, err = w.run(w.repo, "task", "advance", "T-FALSE")
		require.Error(t, err, "advance must refuse when no transition condition holds:\n%s", out)
		assert.Contains(t, out, "no transition")
		assert.Contains(t, out, "work")
		assert.Contains(t, out, "matched")

		stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-FALSE")
		require.NoError(t, err, stdout+stderr)
		var view parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &view), stdout)
		assert.Equal(t, "work", view.Step)
		assert.Equal(t, 1, view.Round)
		require.Len(t, view.Launches, 1)
		assert.Equal(t, "reported", view.Launches[0].Status)
		assert.Equal(t, "DONE", view.Launches[0].Outcome)
	})

	t.Run("task show prints live continues on kept return and toggles held from live limits", func(t *testing.T) {
		w := workspace(t, "", "harnesses:\n  dev: claude\nlimits:\n  claude: {seven_day: 90}\n")
		writeWorkflow(t, w.repo, "keptlive", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Kept session and live limits";
exports.workflow = () => {
  const sm = new StateMachine("keptlive");
  sm.addState("work", new State(
    dev.task((b, task) => {
      b.command("echo {brief}");
      b.continue(task.lastBrief(dev));
      b.say("round " + task.round);
    }).addOutcome("RETRY", "again").addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "work", "RETRY");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-LIVE", "--workflow", "keptlive", "--reason", "live check")
		require.NoError(t, err, out)

		db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
		require.NoError(t, err)
		require.NoError(t, db.SaveSubscription("claude", time.Now(), &agent.Limits{
			Windows: map[string]agent.Window{"seven_day": {UsedPercent: 85}},
		}, nil))
		require.NoError(t, db.Close())

		stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-LIVE")
		require.NoError(t, err, stdout+stderr)
		var v1 parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &v1), stdout)
		require.Len(t, v1.Launches, 1)
		assert.True(t, v1.Launches[0].Keep)
		assert.Empty(t, v1.Launches[0].Continues)
		assert.Empty(t, v1.Launches[0].Held, "85% usage is below live threshold 90%")
		briefRound1 := v1.Launches[0].Brief
		require.NotEmpty(t, briefRound1)

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"harnesses:\n  dev: claude\nlimits:\n  claude: {seven_day: 80}\n",
		), 0o644))
		stdout, stderr, err = w.runSplit(w.repo, "task", "show", "T-LIVE")
		require.NoError(t, err, stdout+stderr)
		var heldView parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &heldView), stdout)
		require.Len(t, heldView.Launches, 1)
		assert.NotEmpty(t, heldView.Launches[0].Held, "lowering live limit to 80% must hold launch at 85% usage")
		assert.Contains(t, heldView.Launches[0].Held, "claude")

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"harnesses:\n  dev: claude\nlimits:\n  claude: {seven_day: 95}\n",
		), 0o644))
		out, err = w.run(w.repo, "task", "report", "T-LIVE", "dev", "RETRY", "--file", writeAnswerFile(t, "r1\n"))
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-LIVE")
		require.NoError(t, err, out)

		stdout, stderr, err = w.runSplit(w.repo, "task", "show", "T-LIVE")
		require.NoError(t, err, stdout+stderr)
		var v2 parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &v2), stdout)
		assert.Equal(t, 2, v2.Round)
		require.Len(t, v2.Launches, 1)
		assert.Empty(t, v2.Launches[0].Held, "raising live limit to 95% clears held")
		assert.Equal(t, briefRound1, v2.Launches[0].Continues, "returning to kept step must print round 1 brief in continues")
	})

	t.Run("helper briefs live under parent-scoped helpers directory and survive parent model swap without overwrite", func(t *testing.T) {
		w := workspace(t, "", "models:\n  developer: [A, B]\n  writer: [W]\n")
		writeWorkflow(t, w.repo, "helpers", `
const { StateMachine, State, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.say("write prose"));
const dev = new Role("developer", (b) => {
  b.say("implement");
  b.helper(writer, "polish");
});
exports.description = "Multi-model parent with helper";
exports.workflow = () => {
  const sm = new StateMachine("helpers");
  sm.addState("work", new State(dev.task("go").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-HELP", "--workflow", "helpers", "--reason", "helpers")
		require.NoError(t, err, out)

		helpersDir := filepath.Join(w.repo, ".lgtm", "tasks", "T-HELP", "briefs", "work", "helpers")
		showByModel := func() map[string]parsedLaunch {
			stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-HELP")
			require.NoError(t, err, stdout+stderr)
			var view parsedTaskView
			require.NoError(t, yaml.Unmarshal([]byte(stdout), &view), stdout)
			m := make(map[string]parsedLaunch, len(view.Launches))
			for _, l := range view.Launches {
				m[l.Model] = l
			}
			return m
		}

		ab := showByModel()
		require.Len(t, ab, 2)
		require.Len(t, ab["A"].Helpers, 1)
		require.Len(t, ab["B"].Helpers, 1)
		briefA := filepath.Join(helpersDir, "developer-A", "1-writer.md")
		briefB := filepath.Join(helpersDir, "developer-B", "1-writer.md")
		assert.Equal(t, briefA, ab["A"].Helpers[0].Brief)
		assert.Equal(t, briefB, ab["B"].Helpers[0].Brief)

		out, err = w.run(w.repo, "task", "report", "T-HELP", "developer", "DONE", "--model", "A", "--file", writeAnswerFile(t, "done by A\n"))
		require.NoError(t, err, out)

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"models:\n  developer: [C, B]\n  writer: [W]\n",
		), 0o644))
		cb := showByModel()
		require.Len(t, cb, 2)
		require.Len(t, cb["C"].Helpers, 1)
		require.Len(t, cb["B"].Helpers, 1)
		briefC := filepath.Join(helpersDir, "developer-C", "1-writer.md")
		assert.Equal(t, briefC, cb["C"].Helpers[0].Brief)
		assert.NotEqual(t, briefA, cb["C"].Helpers[0].Brief, "swapping [A,B] to [C,B] must not reuse A's helper brief path")
		assert.Equal(t, briefB, cb["B"].Helpers[0].Brief)

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"models:\n  developer: [A, B]\n  writer: [W1, W2]\n",
		), 0o644))
		multi := showByModel()
		require.Len(t, multi, 2)
		require.Len(t, multi["A"].Helpers, 2)
		require.Len(t, multi["B"].Helpers, 2)
		assert.ElementsMatch(t, []string{
			filepath.Join(helpersDir, "developer-A", "1-writer-W1.md"),
			filepath.Join(helpersDir, "developer-A", "1-writer-W2.md"),
		}, []string{multi["A"].Helpers[0].Brief, multi["A"].Helpers[1].Brief})
		assert.ElementsMatch(t, []string{
			filepath.Join(helpersDir, "developer-B", "1-writer-W1.md"),
			filepath.Join(helpersDir, "developer-B", "1-writer-W2.md"),
		}, []string{multi["B"].Helpers[0].Brief, multi["B"].Helpers[1].Brief})

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"models:\n  developer: [A]\n  writer: [W]\n",
		), 0o644))
		single := showByModel()
		require.Len(t, single, 1)
		require.Len(t, single["A"].Helpers, 1)
		assert.Equal(t, filepath.Join(helpersDir, "developer-A", "1-writer.md"), single["A"].Helpers[0].Brief,
			"shrinking to [A] when A already has a stored 1-developer-A.md brief must preserve developer-A helper scope")

		out, err = w.run(w.repo, "task", "create", "T-HELP-SINGLE", "--workflow", "helpers", "--reason", "single model helper")
		require.NoError(t, err, out)
		stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-HELP-SINGLE")
		require.NoError(t, err, stdout+stderr)
		var singleTaskView parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &singleTaskView), stdout)
		require.Len(t, singleTaskView.Launches, 1)
		require.Len(t, singleTaskView.Launches[0].Helpers, 1)
		singleHelpersDir := filepath.Join(w.repo, ".lgtm", "tasks", "T-HELP-SINGLE", "briefs", "work", "helpers")
		assert.Equal(t, filepath.Join(singleHelpersDir, "developer", "1-writer.md"), singleTaskView.Launches[0].Helpers[0].Brief)
	})

	t.Run("helper briefs preserve parent model scope across relaunch shrink and switch", func(t *testing.T) {
		w := workspace(t, "", "models:\n  developer: [A, B]\n  writer: [W]\n")
		writeWorkflow(t, w.repo, "helpers", `
const { StateMachine, State, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.say("write prose"));
const dev = new Role("developer", (b) => {
  b.say("implement");
  b.helper(writer, "polish");
});
exports.description = "Relaunch shrink and switch helper paths";
exports.workflow = () => {
  const sm = new StateMachine("helpers");
  sm.addState("work", new State(dev.task("go").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-HELP-REL", "--workflow", "helpers", "--reason", "relaunch shrink switch")
		require.NoError(t, err, out)

		out, err = w.run(w.repo, "task", "report", "T-HELP-REL", "developer", "DONE", "--model", "A", "--file", writeAnswerFile(t, "A v1\n"))
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-HELP-REL", "developer", "DONE", "--model", "B", "--file", writeAnswerFile(t, "B v1\n"))
		require.NoError(t, err, out)

		out, err = w.run(w.repo, "task", "relaunch", "T-HELP-REL", "developer", "--model", "A")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "relaunch", "T-HELP-REL", "developer", "--model", "B")
		require.NoError(t, err, out)

		helpersDir := filepath.Join(w.repo, ".lgtm", "tasks", "T-HELP-REL", "briefs", "work", "helpers")
		showFirst := func() parsedLaunch {
			stdout, stderr, err := w.runSplit(w.repo, "task", "show", "T-HELP-REL")
			require.NoError(t, err, stdout+stderr)
			var view parsedTaskView
			require.NoError(t, yaml.Unmarshal([]byte(stdout), &view), stdout)
			require.Len(t, view.Launches, 1)
			return view.Launches[0]
		}

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"models:\n  developer: [A]\n  writer: [W]\n",
		), 0o644))
		launchA := showFirst()
		require.Len(t, launchA.Helpers, 1)
		wantA := filepath.Join(helpersDir, "developer-A", "1.2-writer.md")
		assert.Equal(t, wantA, launchA.Helpers[0].Brief)

		out, err = w.run(w.repo, "task", "report", "T-HELP-REL", "developer", "DONE", "--file", writeAnswerFile(t, "A v2\n"))
		require.NoError(t, err, out)

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte(
			"models:\n  developer: [B]\n  writer: [W]\n",
		), 0o644))
		launchB := showFirst()
		require.Len(t, launchB.Helpers, 1)
		wantB := filepath.Join(helpersDir, "developer-B", "1.2-writer.md")
		assert.Equal(t, wantB, launchB.Helpers[0].Brief)
		assert.NotEqual(t, launchA.Helpers[0].Brief, launchB.Helpers[0].Brief,
			"shrinking [A,B] to [A] then switching to [B] must keep helper briefs distinct")
	})
}

func TestWorkflowWalkPrintsBriefsTransitionsAndDryRunCommandsWithoutExecuting(t *testing.T) {
	w := workspace(t, "", "")
	marker := filepath.Join(t.TempDir(), "walk-side-effect")
	writeWorkflow(t, w.repo, "walkme", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.say("do the work"));
exports.description = "Walkable workflow";
exports.workflow = () => {
  const sm = new StateMachine("walkme");
  sm.addState("prep", State.code(async (task, sh) => {
    await sh("touch", [`+"`"+filepath.ToSlash(marker)+"`"+`]);
    return "OK";
  }).addOutcome("OK", "ready"));
  sm.addState("work", new State(dev.task("build it").addOutcome("DONE", "built")));
  sm.addExit("done");
  sm.setStartState("prep");
  sm.addTransition("prep", "work", "OK");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "workflow", "walk", "walkme", "DONE")
	require.NoError(t, err, out)
	assert.NoFileExists(t, marker, "workflow walk must not execute code step commands")
	assert.Contains(t, out, "touch")
	assert.Contains(t, out, "do the work")
	assert.Contains(t, out, "build it")
	assert.Contains(t, out, "done")
}

func TestLegacyPipelineKeyAndUnknownHarnessAreRefused(t *testing.T) {
	w := workspace(t, "pipeline:\n  initial: a\n  states:\n    a: {on: {DONE: b}}\n    b: {type: final}\n", "")
	out, err := w.run(w.repo, "config")
	require.Error(t, err)
	assert.Contains(t, out, "pipeline")

	w2 := workspace(t, "harnesses:\n  qa: unknown-driver\n", "")
	out, err = w2.run(w2.repo, "config")
	require.Error(t, err)
	assert.Contains(t, out, "unknown-driver")
}

func TestChainedCodeStepFailureRollsBackPriorTaskSetAndPreservesState(t *testing.T) {
	helper := buildTestCmd(t)
	helperJS := strconv.Quote(helper)
	helperYAML := strconv.Quote(helper)

	w := workspace(t, "", "allowed-programs: ["+helperYAML+"]\n")
	writeWorkflow(t, w.repo, "chain", `
const { StateMachine, State, Role } = require("lgtm");
const HELPER = `+helperJS+`;
const dev = new Role("dev");
exports.description = "Chained code step rollback";
exports.workflow = () => {
  const sm = new StateMachine("chain");
  sm.addState("start", new State(
    dev.task("go").addOutcome("CHAIN_FAIL", "run chain").addOutcome("INSPECT", "inspect data")
  ));
  sm.addState("step1", State.code(async (task, sh) => {
    await sh.must(HELPER, ["-out", "step1 ok\n"]);
    task.set("chained_key", "from-step1");
    return "NEXT";
  }).addOutcome("NEXT", "to step2"));
  sm.addState("step2", State.code(async (task, sh) => {
    await sh.must(HELPER, ["-out", "step2 failing\n", "-err", "step2 boom\n", "-exit", "5"]);
    return "OK";
  }).addOutcome("OK", "done"));
  sm.addState("inspect", new State(
    dev.task((b, task) => b.say("chained_key=" + String(task.get("chained_key")))).addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "step1", "CHAIN_FAIL");
  sm.addTransition("start", "inspect", "INSPECT");
  sm.addTransition("step1", "step2", "NEXT");
  sm.addTransition("step2", "done", "OK");
  sm.addTransition("inspect", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-CHAIN", "--workflow", "chain", "--reason", "chain rollback")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "report", "T-CHAIN", "dev", "CHAIN_FAIL", "--file", writeAnswerFile(t, "chain\n"))
	require.NoError(t, err, out)

	stdout, stderr, err := w.runSplit(w.repo, "task", "advance", "T-CHAIN")
	require.Error(t, err)
	var failView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &failView), "stdout:\n%s\nstderr:\n%s", stdout, stderr)
	require.Len(t, failView.CodeSteps, 2)
	assert.Equal(t, "step1", failView.CodeSteps[0].Step)
	assert.Equal(t, "NEXT", failView.CodeSteps[0].Outcome)
	assert.Equal(t, "step2", failView.CodeSteps[1].Step)
	require.Len(t, failView.CodeSteps[1].Commands, 1)
	require.NotNil(t, failView.CodeSteps[1].Commands[0].ExitCode)
	assert.Equal(t, 5, *failView.CodeSteps[1].Commands[0].ExitCode)

	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	runID, err := db.Run(w.repo)
	require.NoError(t, err)
	st, err := db.State(runID)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	tk := st.Tasks["T-CHAIN"]
	require.NotNil(t, tk)
	assert.Equal(t, "start", tk.Step)
	assert.Equal(t, 1, tk.Round)
	require.Len(t, tk.Visits, 1)
	assert.Equal(t, "start", tk.Visits[0].Step)
	assert.True(t, tk.Visits[0].Left.IsZero(), "visit must remain open after chained code-step failure")
	require.Len(t, tk.Visits[0].Reports, 1)
	assert.Equal(t, "CHAIN_FAIL", tk.Visits[0].Reports[0].Outcome)
	assert.False(t, tk.Visits[0].Reports[0].Superseded)
	assert.NotContains(t, tk.Data, "chained_key", "task.set from step1 must be rolled back when step2 fails")

	out, err = w.run(w.repo, "task", "relaunch", "T-CHAIN", "dev")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "report", "T-CHAIN", "dev", "INSPECT", "--file", writeAnswerFile(t, "inspect\n"))
	require.NoError(t, err, out)
	stdout, stderr, err = w.runSplit(w.repo, "task", "advance", "T-CHAIN")
	require.NoError(t, err, stdout+stderr)
	var inspectView parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &inspectView), stdout)
	assert.Equal(t, "inspect", inspectView.Step)
	require.Len(t, inspectView.Launches, 1)
	assert.Equal(t, []string{"chained_key=undefined"}, inspectView.Launches[0].Say)
}

func TestMultiModuleWorkflowSnapshotIsolatesRequiredModulesAcrossAdvance(t *testing.T) {
	w := workspace(t, "", "")
	rolesPath := writeWorkflow(t, w.repo, "shared_roles", `
const { Role } = require("lgtm");
exports.dev = new Role("dev", (b) => b.say("dev-role-v1"));
exports.rev = new Role("rev", (b) => b.say("reviewer-role-v1"));
`)
	wfPath := writeWorkflow(t, w.repo, "multimod", `
const { StateMachine, State } = require("lgtm");
const { dev, rev } = require("./shared_roles");
exports.description = "Multi-module snapshot test";
exports.workflow = () => {
  const sm = new StateMachine("multimod");
  sm.addState("work", new State(dev.task("step-work-v1").addOutcome("DONE", "done")));
  sm.addState("review", new State(rev.task("step-review-v1").addOutcome("PASS", "pass")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "review", "DONE");
  sm.addTransition("review", "done", "PASS");
  return sm;
};
`)

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-SNAP", "--workflow", "multimod", "--reason", "multi-module snapshot")
	require.NoError(t, err, out)

	require.NoError(t, os.WriteFile(rolesPath, []byte(`
const { Role } = require("lgtm");
exports.dev = new Role("dev", (b) => b.say("dev-role-v2-on-disk"));
exports.rev = new Role("rev", (b) => b.say("reviewer-role-v2-on-disk"));
`), 0o644))
	require.NoError(t, os.WriteFile(wfPath, []byte(`
const { StateMachine, State } = require("lgtm");
const { dev, rev } = require("./shared_roles");
exports.description = "Edited on disk";
exports.workflow = () => {
  const sm = new StateMachine("multimod");
  sm.addState("work", new State(dev.task("step-work-v2-on-disk").addOutcome("DONE", "done")));
  sm.addState("review", new State(rev.task("step-review-v2-on-disk").addOutcome("PASS", "pass")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "review", "DONE");
  sm.addTransition("review", "done", "PASS");
  return sm;
};
`), 0o644))

	out, err = w.run(w.repo, "task", "report", "T-SNAP", "dev", "DONE", "--file", writeAnswerFile(t, "work done\n"))
	require.NoError(t, err, out)
	stdout, stderr, err := w.runSplit(w.repo, "task", "advance", "T-SNAP")
	require.NoError(t, err, stdout+stderr)

	var view parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &view), stdout)
	assert.Equal(t, "review", view.Step)
	require.Len(t, view.Launches, 1)
	assert.Equal(t, []string{"reviewer-role-v1", "step-review-v1"}, view.Launches[0].Say,
		"advancing to review must compute briefs from snapshotted required modules, not edited disk files")
}

func TestLegacyYAMLTaskRefusedOnTaskAdvanceWithVisitPreserved(t *testing.T) {
	w := workspace(t, "", "")
	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)

	entered := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	runID, err := db.Run(w.repo)
	require.NoError(t, err)
	require.NoError(t, db.Change(runID, store.Call{
		Time: entered, Command: "legacy", Task: "T-LEGACY", Actor: store.ActorOrchestrator,
	}, func(tx *store.Tx) error {
		return tx.SaveTask("T-LEGACY", &pipeline.Task{
			SDKVersion: 0,
			Step:       "build",
			Round:      1,
			Visits:     []pipeline.Visit{{Step: "build", Round: 1, Entered: entered}},
		})
	}))
	require.NoError(t, db.Close())

	out, err = w.run(w.repo, "task", "advance", "T-LEGACY")
	require.Error(t, err)
	assert.Contains(t, out, "YAML pipeline")

	db, err = store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	st, err := db.State(runID)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	tk := st.Tasks["T-LEGACY"]
	require.NotNil(t, tk)
	assert.Equal(t, 0, tk.SDKVersion)
	assert.Equal(t, "build", tk.Step)
	assert.Equal(t, 1, tk.Round)
	require.Len(t, tk.Visits, 1)
	assert.Equal(t, "build", tk.Visits[0].Step)
	assert.True(t, tk.Visits[0].Left.IsZero(), "open visit on legacy task must remain intact after refusal")
}

func TestCheckMarksUnlimitedLoopWithWarningAndRunsWorkflowChecks(t *testing.T) {
	helper := buildTestCmd(t)
	helperJS := strconv.Quote(helper)
	helperYAML := strconv.Quote(helper)

	w := workspace(t, "", "allowed-programs: [git, "+helperYAML+"]\n")
	writeWorkflow(t, w.repo, "looped", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Unlimited loop workflow";
exports.workflow = () => {
  const sm = new StateMachine("looped");
  sm.addCheck("git", "git", ["--version"]);
  sm.addState("a", new State(dev.task("work").addOutcome("LOOP", "again").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "a", "LOOP");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "check", "looped")
	require.NoError(t, err, out)
	assert.Contains(t, out, "WARN")
	assert.Contains(t, out, "may not end")
	assert.Contains(t, out, "git")

	writeWorkflow(t, w.repo, "badcheck", `
const { StateMachine, State, Role } = require("lgtm");
const HELPER = `+helperJS+`;
const dev = new Role("dev");
exports.description = "Failing check workflow";
exports.workflow = () => {
  const sm = new StateMachine("badcheck");
  sm.addCheck("probe", HELPER, ["-err", "probe broken\n", "-exit", "3"]);
  sm.addState("a", new State(dev.task("work").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	out, err = w.run(w.repo, "check", "badcheck")
	require.Error(t, err)
	assert.Contains(t, out, "probe")
	assert.Contains(t, out, "3")
}

func TestReferenceWorkflowPassesCheckInIsolatedRepo(t *testing.T) {
	w := workspace(t, "", "")
	srcDir, err := filepath.Abs(filepath.Join("..", "..", "skills", "setup-lgtm", "workflows"))
	require.NoError(t, err)
	entries, err := os.ReadDir(srcDir)
	require.NoError(t, err)
	dstDir := filepath.Join(w.repo, "lgtm", "workflows")
	require.NoError(t, os.MkdirAll(dstDir, 0o755))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dstDir, e.Name()), data, 0o644))
	}

	out, err := w.run(w.repo, "check", "task")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow.task")
}

func TestReadmeSmallestExamplePassesCheck(t *testing.T) {
	readmeBytes, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	require.NoError(t, err)
	readme := string(readmeBytes)

	idx := strings.Index(readme, "smallest working example")
	require.Greater(t, idx, 0, "README.md must contain the smallest working example section")
	section := readme[idx:]

	yamlRe := regexp.MustCompile("(?s)```yaml\\r?\\n(.*?)```")
	jsRe := regexp.MustCompile("(?s)```js\\r?\\n(.*?)```")
	yamlMatch := yamlRe.FindStringSubmatch(section)
	jsMatch := jsRe.FindStringSubmatch(section)
	require.Len(t, yamlMatch, 2, "README.md smallest example must include a yaml block")
	require.Len(t, jsMatch, 2, "README.md smallest example must include a js block")

	w := workspace(t, "", "")
	// Replace personal lgtm.yaml so settings come strictly from README's example YAML, swapping only
	// skill-dirs and prices to local temp paths for offline isolated execution.
	require.NoError(t, os.Remove(filepath.Join(w.config, "lgtm", "lgtm.yaml")))
	exampleYAML := regexp.MustCompile(`(?m)^skill-dirs:.*$`).ReplaceAllString(yamlMatch[1], "skill-dirs: ["+strconv.Quote(w.skills)+"]")
	exampleYAML = regexp.MustCompile(`(?m)^prices:.*$`).ReplaceAllString(exampleYAML, "prices: "+strconv.Quote(w.prices))
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.yaml"), []byte(exampleYAML), 0o644))
	writeWorkflow(t, w.repo, "task", jsMatch[1])

	out, err := w.run(w.repo, "check", "task")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow.task")
}
