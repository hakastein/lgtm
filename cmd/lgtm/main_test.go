package main_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/repo"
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
	run      func(dir string, args ...string) (string, error)
	runSplit func(dir string, args ...string) (stdout, stderr string, err error)
}

func workspace(t *testing.T, repoYAML, localYAML string) env {
	t.Helper()
	return workspaceWithPersonal(t, repoYAML, localYAML, "")
}

func workspaceWithPersonal(t *testing.T, repoYAML, localYAML, personalOverride string) env {
	t.Helper()
	dir := t.TempDir()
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
	ExitCode int      `yaml:"exit-code"`
}

type parsedCodeStep struct {
	Step     string             `yaml:"step"`
	Commands []parsedCommandLog `yaml:"commands"`
	Outcome  string             `yaml:"outcome"`
	Reroute  string             `yaml:"reroute"`
	Error    string             `yaml:"error"`
}

type parsedLaunch struct {
	Slot    string   `yaml:"slot"`
	Role    string   `yaml:"role"`
	Model   string   `yaml:"model"`
	Say     []string `yaml:"say"`
	Brief   string   `yaml:"brief"`
	Answer  string   `yaml:"answer"`
	Attempt int      `yaml:"attempt"`
	Status  string   `yaml:"status"`
	Outcome string   `yaml:"outcome"`
	Reason  string   `yaml:"reason"`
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

	// Passing an explicit event at an agent step must be refused even after all launches have reported.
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

	// Owner gate: missing event and undeclared event both refuse while keeping task on gate.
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
		out, err = w.run(w.repo, "task", "report", "T-2", "dev", "DONE", "--file", writeAnswerFile(t, "first\n"))
		require.NoError(t, err, out)

		stdout, stderr, err := w.runSplit(w.repo, "task", "relaunch", "T-2", "dev")
		require.NoError(t, err, stdout+stderr)
		var rel parsedLaunch
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rel), stdout)
		require.NotEmpty(t, rel.Answer)
		assert.Contains(t, rel.Answer, "1.2-dev.md")

		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.local.yaml"), []byte("models:\n  dev: [m1, m2]\n"), 0o644))
		stdout, stderr, err = w.runSplit(w.repo, "task", "report", "T-2", "dev", "DONE", "--model", "m1", "--file", writeAnswerFile(t, "second\n"))
		require.NoError(t, err, stdout+stderr)
		var rep map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &rep), stdout)
		assert.Equal(t, rel.Answer, rep["answer"], "report must write to the open relaunch row's stored AnswerPath")
		assert.FileExists(t, rel.Answer)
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

	t.Run("concurrent task report calls for two models of same slot both persist", func(t *testing.T) {
		w := workspace(t, "", "models:\n  dev: [m1, m2]\n")
		writeWorkflow(t, w.repo, "live", wfSrc)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)

		ans1 := writeAnswerFile(t, "answer m1\n")
		ans2 := writeAnswerFile(t, "answer m2\n")
		for i := 1; i <= 5; i++ {
			id := "T-CONC-" + strconv.Itoa(i)
			out, err = w.run(w.repo, "task", "create", id, "--workflow", "live", "--reason", "concurrent")
			require.NoError(t, err, out)

			start := make(chan struct{})
			var wg sync.WaitGroup
			errs := make([]error, 2)
			outs := make([]string, 2)
			for idx, spec := range []struct{ model, file string }{{"m1", ans1}, {"m2", ans2}} {
				wg.Add(1)
				go func(j int, model, file string) {
					defer wg.Done()
					<-start
					outs[j], errs[j] = w.run(w.repo, "task", "report", id, "dev", "DONE", "--model", model, "--file", file)
				}(idx, spec.model, spec.file)
			}
			close(start)
			wg.Wait()
			require.NoError(t, errs[0], outs[0])
			require.NoError(t, errs[1], outs[1])

			advOut, err := w.run(w.repo, "task", "advance", id)
			require.NoError(t, err, "both concurrent model reports must persist on %s: %s", id, advOut)
			assert.Contains(t, advOut, "step: done")
		}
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

		// Failure in code step: structured stdout/stderr/exit-code and metadata printed, task stays before step.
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
		assert.Equal(t, "partial stdout", failView.CodeSteps[0].Commands[0].Stdout)
		assert.Equal(t, "bad news", failView.CodeSteps[0].Commands[0].Stderr)
		assert.Equal(t, 4, failView.CodeSteps[0].Commands[0].ExitCode)

		showOut, err := w.run(w.repo, "task", "show", "T-FAIL")
		require.NoError(t, err, showOut)
		assert.Contains(t, showOut, "step: start", "failed code step keeps task before the step")

		// Success in code step: structured stdout/stderr/exit-code=0 and workflow metadata printed.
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
		assert.Equal(t, "hello from code step", okView.CodeSteps[0].Commands[0].Stdout)
		assert.Equal(t, "ok notice", okView.CodeSteps[0].Commands[0].Stderr)
		assert.Equal(t, 0, okView.CodeSteps[0].Commands[0].ExitCode)

		// Post-code step error (missing model on entered agent step): still prints workflow metadata and executed code-steps.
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
		assert.Equal(t, "ran before model error", postErrView.CodeSteps[0].Commands[0].Stdout)
		assert.Equal(t, 0, postErrView.CodeSteps[0].Commands[0].ExitCode)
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
		assert.Contains(t, out, helper)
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
	runGit(t, w.repo, "init", "-q", "-b", "main")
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
