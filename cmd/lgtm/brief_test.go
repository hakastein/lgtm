package main_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const briefedWorkflow = `
const { Workflow, Step, Role, file } = require("lgtm");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const dev = new Role("dev");
exports.description = "Briefs";
exports.workflow = () => {
  const wf = new Workflow("briefed");
  wf.setWorktree("wt");
  wf.addStep("plan", new Step(dev.slot("plan it").addOutcome("DONE", "planned")));
  wf.addStep("build", new Step(
    dev.slot((b, task) => {
      b.addInstruction("first line\nsecond line");
      b.addInstruction(file("dev.md"));
      b.addSkill("lgtm");
      b.addAttachment(task.lastAnswer("plan"));
      b.setSoul("soul.md");
      b.addLaunchInstruction("outside a sandbox");
    })
      .addHelper(writer)
      .addOutcome("DONE", "built")
  ));
  wf.addExit("done");
  wf.setStartStep("plan");
  wf.addTransition("plan", "build", "DONE");
  wf.addTransition("build", "done", "DONE");
  return wf;
};
`

func TestABriefHoldsAllThatAnAgentNeeds(t *testing.T) {
	w := workspace(t, "", "")
	for _, name := range []string{"dev.md", "soul.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(w.repo, name), []byte("text\n"), 0o644))
	}
	require.NoError(t, os.Mkdir(filepath.Join(w.repo, "wt"), 0o755))
	writeWorkflow(t, w.repo, "briefed", briefedWorkflow)
	startRun(t, w)
	w.must(t, "task", "create", "T-1", "--workflow", "briefed", "--reason", "briefs")
	interview := filepath.Join(w.repo, ".lgtm", "interview.md")
	require.NoError(t, os.WriteFile(interview, []byte("## T-1\n"), 0o644))
	plan := yamlMap(t, w.must(t, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "plan\n"), "--attach", writeAnswerFile(t, "sketch\n")))["answer"].(string)

	launch := decodeView(t, w.must(t, "task", "advance", "T-1")).Launches[0]

	text, helper := readFile(t, launch.Brief), launch.Helpers[0].Brief
	assert.Contains(t, text, "1. first line\n   second line\n2. Read and follow `"+filepath.Join(w.repo, "dev.md")+"`\n")
	assert.Contains(t, text, "- `"+plan+"`\n- `"+strings.TrimSuffix(plan, ".md")+"`\n", "an answer comes with what it attached")
	for _, want := range []string{
		filepath.Join(w.repo, ".lgtm", "tasks", "T-1", "task.md"), interview, filepath.Join(w.repo, "wt"), filepath.Join(w.repo, "soul.md"),
		"Skills: lgtm", helper, "- DONE: built\n", "- CANNOT: ", "    lgtm task report T-1 dev <outcome> --file <path>\n",
	} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "outside a sandbox", "a launch instruction is for the orchestrator")
	assert.NotContains(t, text, "not created yet")
	assert.Contains(t, readFile(t, helper), "1. write prose\n")
	assert.NotContains(t, readFile(t, helper), "lgtm task report", "a helper answers the role that called it")
}

func TestShowWritesOnlyTheBriefsThatAreMissing(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "briefed", briefedWorkflow)
	startRun(t, w)
	first := decodeView(t, w.must(t, "task", "create", "T-1", "--workflow", "briefed", "--reason", "briefs")).Launches[0].Brief
	assert.NotContains(t, readFile(t, first), "interview.md", "the owner has said nothing yet")
	assert.Contains(t, readFile(t, first), ", not created yet")
	require.NoError(t, os.WriteFile(first, []byte("kept\n"), 0o644))

	showTask(t, w, "T-1")
	assert.Equal(t, "kept\n", readFile(t, first))

	w.must(t, "config", "set", "models={default: [m, n]}")
	launches := showTask(t, w, "T-1").Launches
	require.Len(t, launches, 2)
	for _, l := range launches {
		assert.Contains(t, readFile(t, l.Brief), "--model "+l.Model)
	}
}
