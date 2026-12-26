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
	runAs    func(harness, dir string, args ...string) (string, error)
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
	// The old personal location: nothing in it is read.
	config := t.TempDir()
	personal := personalOverride
	if personal == "" {
		personal = "models:\n  default: [m]\nskill-dirs: [" + strconv.Quote(skills) + "]\n"
	}
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".lgtm"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".lgtm", "lgtm.yaml"), []byte(personal), 0o644))

	if localYAML != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.local.yaml"), []byte(localYAML), 0o644))
	}

	sessionVars := map[string]string{"claude": "CLAUDE_CODE_SESSION_ID", "codex": "CODEX_THREAD_ID", "antigravity": "ANTIGRAVITY_CONVERSATION_ID"}
	makeEnvAs := func(harness string) []string {
		var base []string
		for _, kv := range repo.CleanGitEnv(os.Environ()) {
			name, _, _ := strings.Cut(kv, "=")
			drop := false
			for _, v := range sessionVars {
				drop = drop || name == v
			}
			if !drop {
				base = append(base, kv)
			}
		}
		if harness != "" {
			base = append(base, sessionVars[harness]+"=lgtm-test-session")
		}
		return append(base,
			"HOME="+home,
			"USERPROFILE="+home,
			"XDG_CONFIG_HOME="+config,
			"APPDATA="+config,
			"XDG_DATA_HOME="+data,
			"LOCALAPPDATA="+data,
			"XDG_CACHE_HOME="+cache,
		)
	}
	makeEnv := func() []string { return makeEnvAs("") }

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
		runAs: func(harness, workdir string, args ...string) (string, error) {
			cmd := exec.Command(lgtm, args...)
			cmd.Dir = workdir
			cmd.Env = makeEnvAs(harness)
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
	appendTo := flag.String("append", "", "")
	errOut := flag.String("err", "", "")
	code := flag.Int("exit", 0, "")
	flag.Parse()
	if *appendTo != "" {
		f, err := os.OpenFile(*appendTo, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			os.Exit(99)
		}
		fmt.Fprintln(f, "ran")
		f.Close()
	}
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
	path := filepath.Join(dir, ".lgtm", "workflows", name+".js")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	return path
}

func writeTestdataWorkflow(t *testing.T, repo, file, name string, constants ...string) {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "workflows", file+".js"))
	require.NoError(t, err)
	writeWorkflow(t, repo, name, strings.Join(append(constants, string(src)), "\n"))
}

func (e env) must(t *testing.T, args ...string) string {
	t.Helper()
	stdout, stderr, err := e.runSplit(e.repo, args...)
	require.NoError(t, err, stdout+stderr)
	return stdout
}

func (e env) refused(t *testing.T, want string, args ...string) {
	t.Helper()
	out, err := e.run(e.repo, args...)
	require.Error(t, err, out)
	assert.Contains(t, out, want)
}

func (e env) finish(t *testing.T, id string) {
	t.Helper()
	e.must(t, "task", "report", id, "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
	e.must(t, "task", "advance", id)
}

func yamlMap(t *testing.T, out string) map[string]any {
	t.Helper()
	var v map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &v), out)
	return v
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

type parsedInstruction struct {
	Text string `yaml:"text"`
	File string `yaml:"file"`
}

type parsedOutcome struct {
	Name    string `yaml:"name"`
	Meaning string `yaml:"meaning"`
}

type parsedHelper struct {
	Slot               string              `yaml:"slot"`
	Role               string              `yaml:"role"`
	Model              string              `yaml:"model"`
	Effort             string              `yaml:"effort"`
	Harness            string              `yaml:"harness"`
	Soul               string              `yaml:"soul"`
	Instructions       []parsedInstruction `yaml:"instructions"`
	Skills             []string            `yaml:"skills"`
	Attachments        []string            `yaml:"attachments"`
	Commands           []string            `yaml:"commands"`
	LaunchInstructions []string            `yaml:"launch-instructions"`
	Brief              string              `yaml:"brief"`
	Held               string              `yaml:"held"`
}

type parsedLaunch struct {
	Slot               string              `yaml:"slot"`
	Role               string              `yaml:"role"`
	Model              string              `yaml:"model"`
	Effort             string              `yaml:"effort"`
	Harness            string              `yaml:"harness"`
	Soul               string              `yaml:"soul"`
	Instructions       []parsedInstruction `yaml:"instructions"`
	Skills             []string            `yaml:"skills"`
	Attachments        []string            `yaml:"attachments"`
	Commands           []string            `yaml:"commands"`
	LaunchInstructions []string            `yaml:"launch-instructions"`
	Resume             string              `yaml:"resume"`
	Interactive        bool                `yaml:"interactive"`
	Outcomes           []parsedOutcome     `yaml:"outcomes"`
	Brief              string              `yaml:"brief"`
	Answer             string              `yaml:"answer"`
	Attempt            int                 `yaml:"attempt"`
	Status             string              `yaml:"status"`
	Outcome            string              `yaml:"outcome"`
	Reason             string              `yaml:"reason"`
	Held               string              `yaml:"held"`
	Helpers            []parsedHelper      `yaml:"helpers"`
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
	Instructions   []parsedInstruction `yaml:"instructions"`
	Attachments    []string            `yaml:"attachments"`
	Commands       []string            `yaml:"commands"`
	Outcomes       []parsedOutcome     `yaml:"outcomes"`
	Answers        map[string][]string `yaml:"answers"`
	Launches       []parsedLaunch      `yaml:"launches"`
	Reroute        *parsedReroute      `yaml:"reroute"`
	RanOut         []string            `yaml:"ran-out"`
	Loops          []string            `yaml:"loops"`
	Error          string              `yaml:"error"`
}

func texts(items []parsedInstruction) []string {
	var out []string
	for _, it := range items {
		if it.Text != "" {
			out = append(out, it.Text)
		}
	}
	return out
}

func showTask(t *testing.T, w env, id string) parsedTaskView {
	t.Helper()
	stdout, stderr, err := w.runSplit(w.repo, "task", "show", id)
	require.NoError(t, err, stdout+stderr)
	var v parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(stdout), &v), stdout)
	return v
}

func readCommandLog(t *testing.T, path string) parsedCommandLog {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var c parsedCommandLog
	require.NoError(t, yaml.Unmarshal(data, &c), string(data))
	return c
}

func TestTaskGoesThroughReportsGateAndRerouteOnItsSnapshot(t *testing.T) {
	w := workspace(t, "", "")
	writeTestdataWorkflow(t, w.repo, "demo", "demo")
	writeTestdataWorkflow(t, w.repo, "hotfix", "hotfix")
	startRun(t, w)
	ans := writeAnswerFile(t, "answer\n")

	created := decodeView(t, w.must(t, "task", "create", "T-1", "--workflow", "demo", "--reason", "implement feature"))
	assert.Equal(t, "demo", created.Workflow)
	assert.Equal(t, "work", created.Step)
	require.Len(t, created.Launches, 1)
	assert.Contains(t, texts(created.Launches[0].Instructions), "work on T-1 (implement feature)")
	writeWorkflow(t, w.repo, "demo", `throw new Error("edited after create");`)
	assert.Equal(t, created, showTask(t, w, "T-1"))

	w.refused(t, "has not reported yet", "task", "advance", "T-1")
	w.refused(t, "not declared", "task", "report", "T-1", "dev", "BOGUS", "--file", ans)
	w.refused(t, "no-such-wf", "task", "report", "T-1", "dev", "rerouted", "--workflow", "no-such-wf", "--file", ans)
	w.must(t, "task", "report", "T-1", "dev", "CANNOT", "--reason", "blocked on fixture", "--file", ans)
	w.refused(t, "blocked on fixture", "task", "advance", "T-1")
	assert.Contains(t, w.must(t, "task", "relaunch", "T-1", "dev"), "1.2-dev")
	w.must(t, "task", "report", "T-1", "dev", "DONE", "--file", ans)

	gate := decodeView(t, w.must(t, "task", "advance", "T-1"))
	assert.Equal(t, "gate", gate.Step)
	assert.Equal(t, "gate", gate.Kind)
	assert.Equal(t, []string{"approve work"}, texts(gate.Instructions))
	assert.Len(t, gate.Outcomes, 2)

	retry := decodeView(t, w.must(t, "task", "advance", "T-1", "RETRY"))
	assert.Equal(t, "work", retry.Step)
	assert.Equal(t, 2, retry.Round)

	w.must(t, "task", "report", "T-1", "dev", "DONE", "--file", ans)
	w.must(t, "task", "relaunch", "T-1", "dev")
	w.must(t, "task", "report", "T-1", "dev", "rerouted", "--workflow", "hotfix", "--file", ans)
	rerouted := decodeView(t, w.must(t, "task", "advance", "T-1"))
	assert.Equal(t, "rerouted", rerouted.Step)
	require.NotNil(t, rerouted.Reroute)
	assert.Equal(t, "hotfix", rerouted.Reroute.Workflow)
	var answers []string
	for _, p := range rerouted.Reroute.Answers["work"] {
		answers = append(answers, filepath.Base(p))
	}
	assert.Equal(t, []string{"1.2-dev.md", "2.2-dev.md"}, answers, "superseded answers stay behind")

	assert.Contains(t, w.must(t, "workflow", "draw", "--task", "T-1"), "The task is on <b>rerouted</b>")
}

func TestLiveModelsRelaunchPathPreservationAndModelUpdate(t *testing.T) {
	wfSrc := `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Live models test";
exports.workflow = () => {
  const sm = new Workflow("live");
  sm.addStep("work", new Step(
    dev.slot((b, task) => b.addInstruction("work on " + task.id)).addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartStep("work");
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
		assert.Contains(t, texts(view.Launches[0].Instructions), "work on T-1")
		assert.Contains(t, texts(view.Launches[1].Instructions), "work on T-1")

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

func TestInGroupAndGroupExitLimitsExhaustThroughCLIAndPopulateRanOut(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "limits", `
const { Workflow, Step, Gate, Role, limit } = require("lgtm");
const dev = new Role("dev");
exports.description = "In-group and group-exit limits";
exports.workflow = () => {
  const g = new Workflow("g");
  g.addStep("work", new Step(dev.slot("try").addOutcome("RETRY", "again").addOutcome("DONE", "done")));
  g.addExit("ok");
  g.addExit("reset");
  g.setStartStep("work");
  g.addTransition("work", "work", "RETRY", limit(1));
  g.addTransition("work", "reset", "RETRY");
  g.addTransition("work", "ok", "DONE");

  const sm = new Workflow("limits");
  sm.addStep("g", g);
  sm.addStep("gate", new Gate("limits exhausted").addOutcome("PASS", "stop"));
  sm.addExit("done");
  sm.setStartStep("g");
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
	assert.Equal(t, "gate", gate.Kind)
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Cross-slot filename collision";
exports.workflow = () => {
  const sm = new Workflow("col");
  sm.addStep("work", new Step(
    dev.slot("slot dev").as("dev").addOutcome("DONE", "done"),
    dev.slot("slot dev-x").as("dev-x").addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartStep("work");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Broken target workflow";
exports.workflow = () => {
  const sm = new Workflow("broken");
  sm.addStep("a", new Step(dev.slot("a").addOutcome("DONE", "done")));
  sm.addStep("orphan", new Step(dev.slot("orphan").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("orphan", "done", "DONE");
  return sm;
};
`)
	writeWorkflow(t, w.repo, "src", `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const dev = new Role("dev");
exports.description = "Source workflow";
exports.workflow = () => {
  const sm = new Workflow("src");
  sm.addStep("start", new Step(
    dev.slot("go")
      .addOutcome(REROUTED, "reroute directly")
  ));
  sm.addExit(REROUTED);
  sm.setStartStep("start");
  sm.addTransition("start", REROUTED, REROUTED);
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
}

func TestTaskShowCachesEntryInstructionsAndResolvesResumeAndLimitsLive(t *testing.T) {
	t.Run("task show keeps entry instructions on repeat calls while round 2 recomputes them", func(t *testing.T) {
		w := workspace(t, "", "")
		writeWorkflow(t, w.repo, "cached", `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Entry instruction caching";
exports.workflow = () => {
  const sm = new Workflow("cached");
  sm.addStep("work", new Step(
    dev.slot((b, task) => b.addInstruction("answers-seen=" + task.answers("work").length))
      .addOutcome("RETRY", "again")
      .addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartStep("work");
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
		assert.Equal(t, []string{"answers-seen=0"}, texts(v1.Launches[0].Instructions),
			"task show must print stored entry instructions instead of re-running instruction functions")

		stdout, stderr, err = w.runSplit(w.repo, "task", "advance", "T-CACHE")
		require.NoError(t, err, stdout+stderr)
		var v2 parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(stdout), &v2), stdout)
		assert.Equal(t, 2, v2.Round)
		require.Len(t, v2.Launches, 1)
		assert.Equal(t, []string{"answers-seen=1"}, texts(v2.Launches[0].Instructions),
			"entering round 2 must compute fresh instructions seeing round 1's answer")
	})

	t.Run("task show prints live resume on kept return and toggles held from live limits", func(t *testing.T) {
		w := workspace(t, "", "harnesses:\n  dev: claude\nlimits:\n  claude: {seven_day: 90}\n")
		writeWorkflow(t, w.repo, "keptlive", `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Kept session and live limits";
exports.workflow = () => {
  const sm = new Workflow("keptlive");
  sm.addStep("work", new Step(
    dev.slot((b, task) => {
      b.resume(dev);
      b.addInstruction("round " + task.round);
    }).addOutcome("RETRY", "again").addOutcome("DONE", "done")
  ));
  sm.addExit("done");
  sm.setStartStep("work");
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
		assert.Equal(t, "new", v1.Launches[0].Resume, "the first launch of a role has no agent to continue")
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
		assert.Equal(t, briefRound1, v2.Launches[0].Resume, "returning to a resumed role must name the round 1 brief to continue")
	})

	t.Run("helper briefs live under parent-scoped helpers directory and survive parent model swap without overwrite", func(t *testing.T) {
		w := workspace(t, "", "models:\n  developer: [A, B]\n  writer: [W]\n")
		writeWorkflow(t, w.repo, "helpers", `
const { Workflow, Step, Gate, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const dev = new Role("developer", (b) => {
  b.addInstruction("implement");
  b.addHelper(writer, "polish");
});
exports.description = "Multi-model parent with helper";
exports.workflow = () => {
  const sm = new Workflow("helpers");
  sm.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartStep("work");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const dev = new Role("developer", (b) => {
  b.addInstruction("implement");
  b.addHelper(writer, "polish");
});
exports.description = "Relaunch shrink and switch helper paths";
exports.workflow = () => {
  const sm = new Workflow("helpers");
  sm.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartStep("work");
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

func TestReferenceWorkflowPassesCheckInIsolatedRepo(t *testing.T) {
	w := workspace(t, "", "")
	srcDir, err := filepath.Abs(filepath.Join("..", "..", "skills", "setup-lgtm", "workflows"))
	require.NoError(t, err)
	entries, err := os.ReadDir(srcDir)
	require.NoError(t, err)
	dstDir := filepath.Join(w.repo, ".lgtm", "workflows")
	require.NoError(t, os.MkdirAll(dstDir, 0o755))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dstDir, e.Name()), data, 0o644))
	}

	out, err := w.run(w.repo, "check")
	require.NoError(t, err, out)
	for _, name := range []string{"task", "supervised-task", "acceptance"} {
		assert.Contains(t, out, "workflow."+name)
	}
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
	require.NoError(t, os.Remove(filepath.Join(w.home, ".lgtm", "lgtm.yaml")))
	exampleYAML := regexp.MustCompile(`(?m)^skill-dirs:.*$`).ReplaceAllString(yamlMatch[1], "skill-dirs: ["+strconv.Quote(w.skills)+"]")
	exampleYAML = regexp.MustCompile(`(?m)^prices:.*$`).ReplaceAllString(exampleYAML, "prices: "+strconv.Quote(w.prices))
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "lgtm.yaml"), []byte(exampleYAML), 0o644))
	writeWorkflow(t, w.repo, "task", jsMatch[1])

	out, err := w.run(w.repo, "check", "task")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow.task")
}

func TestCheckWarnsOnUnlimitedLoopAndPasses(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "looped", `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Unlimited loop workflow";
exports.workflow = () => {
  const sm = new Workflow("looped");
  sm.addStep("a", new Step(dev.slot("work").addOutcome("LOOP", "again").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "a", "LOOP");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "check", "looped")
	require.NoError(t, err, out)
	assert.Contains(t, out, "WARN")
	assert.Contains(t, out, "may not end")
}

func TestAnUnknownHarnessInTheSettingsIsRefused(t *testing.T) {
	w := workspace(t, "harnesses:\n  qa: unknown-driver\n", "")
	w.refused(t, "unknown-driver", "config")
}
