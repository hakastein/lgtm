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

	home, cache := t.TempDir(), t.TempDir()
	// Background processes of lgtm hook may still write here when the test ends: t.TempDir would fail the test on that.
	data, err := os.MkdirTemp("", "lgtm-data-")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(data) })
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

type parsedVisit struct {
	Step    string `yaml:"step"`
	Round   int    `yaml:"round"`
	Outcome string `yaml:"outcome"`
	To      string `yaml:"to"`
	Reason  string `yaml:"reason"`
}

type parsedUnfinished struct {
	File    string `yaml:"file"`
	Program string `yaml:"program"`
	Error   string `yaml:"error"`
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
	History        []parsedVisit       `yaml:"history"`
	Unfinished     []parsedUnfinished  `yaml:"unfinished-commands"`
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
	w.must(t, "task", "report", "T-1", "dev", "AGAIN", "--file", ans)
	assert.Equal(t, 2, decodeView(t, w.must(t, "task", "advance", "T-1")).Round)
	shot := filepath.Join(t.TempDir(), "shot.png")
	require.NoError(t, os.WriteFile(shot, []byte("a picture"), 0o644))
	reported := yamlMap(t, w.must(t, "task", "report", "T-1", "dev", "AGAIN", "--file", ans, "--attach", shot))
	assert.FileExists(t, filepath.Join(strings.TrimSuffix(reported["answer"].(string), ".md"), "shot.png"))

	gate := decodeView(t, w.must(t, "task", "advance", "T-1"))
	assert.Equal(t, "gate", gate.Step)
	assert.Equal(t, "gate", gate.Kind)
	assert.Equal(t, []string{"work --AGAIN--> work: 1 of 1"}, gate.Loops)
	assert.Equal(t, gate.Loops, gate.RanOut)
	assert.Equal(t, []string{"approve work"}, texts(gate.Instructions))
	assert.Len(t, gate.Outcomes, 2)

	retry := decodeView(t, w.must(t, "task", "advance", "T-1", "RETRY"))
	assert.Equal(t, "work", retry.Step)
	assert.Equal(t, 3, retry.Round)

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
	assert.Equal(t, []string{"1.2-dev.md", "2-dev.md", "3.2-dev.md"}, answers, "superseded answers stay behind")

	assert.Contains(t, w.must(t, "workflow", "draw", "--task", "T-1"), "The task is on <b>rerouted</b>")
}

func TestAMoveByHandIsConfirmedByASecondCall(t *testing.T) {
	w := workspace(t, "", "")
	writeTestdataWorkflow(t, w.repo, "demo", "demo")
	startRun(t, w)
	w.must(t, "task", "create", "T-1", "--workflow", "demo", "--reason", "goes wrong")
	args := []string{"task", "move", "T-1", "gate", "--reason", "the work is done elsewhere"}

	w.refused(t, "reason", args[:4]...)
	out, err := w.run(w.repo, args...)
	require.Error(t, err, out)
	assert.Contains(t, out, "lgtm task advance T-1")
	assert.Equal(t, "work", showTask(t, w, "T-1").Step)

	code := regexp.MustCompile(`--confirm \w+`).FindString(out)
	moved := decodeView(t, w.must(t, append(args, strings.Fields(code)...)...))

	assert.Equal(t, "gate", moved.Step)
	assert.Equal(t, []parsedVisit{{Step: "work", Round: 1, Outcome: "moved", To: "gate", Reason: "the work is done elsewhere"}}, moved.History)
	assert.Equal(t, moved, showTask(t, w, "T-1"))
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
