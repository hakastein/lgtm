"use strict";

const { Workflow, Step, Gate, file } = require("lgtm");
const { epicBranch, gitOps, ci } = require("./roles");

const branch = `Branch: ${epicBranch}. Target branch: main.`;

exports.description = `Land the epic: a pull request from ${epicBranch} into main once every task of the epic has landed in it`;

exports.workflow = () => {
  const wf = new Workflow("land");
  wf.setWorktree(".worktrees/{id}");

  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("prepare.md"));
          b.addInstruction(branch);
        })
        .addOutcome("DONE", "worktree stands on the epic branch")
    )
  );

  wf.addStep(
    "pr",
    new Step(
      ci
        .slot((b) => b.addInstruction(`${branch} The pull request goes from ${epicBranch} into main.`))
        .addOutcome("PASS", "pull request open and CI green")
        .addOutcome("FAIL", "CI failed on the epic branch")
    )
  );

  wf.addStep(
    "landing",
    new Gate(`Review the pull request from ${epicBranch} into main and decide whether to land it.`)
      .addOutcome("LANDED", "pull request merged into main")
      .addOutcome("NEEDS_FIX", "the epic branch needs a fix task first")
      .addOutcome("ABANDONED", "abandon landing the epic")
  );

  wf.addStep(
    "cleanup",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("cleanup.md"));
          b.addInstruction(branch);
        })
        .addOutcome("DONE", "worktree and landed epic branch cleaned up")
    )
  );

  wf.addExit("done");
  wf.addExit("needs-fix");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "pr", "DONE");
  wf.addTransition("pr", "landing", "PASS");
  wf.addTransition("pr", "landing", "FAIL");
  wf.addTransition("landing", "cleanup", "LANDED");
  wf.addTransition("landing", "needs-fix", "NEEDS_FIX");
  wf.addTransition("landing", "abandoned", "ABANDONED");
  wf.addTransition("cleanup", "done", "DONE");

  return wf;
};
