"use strict";

const { Workflow, Step, Gate, file } = require("lgtm");
const { epicBranchRule, addTargetBranch, gitOps, ci } = require("./roles");

exports.description = "Land an epic, with the epic itself as the task: a pull request from its branch into the default branch once every task of the epic has landed in it";

exports.workflow = () => {
  const wf = new Workflow("land");
  wf.setWorktree(".worktrees/{id}");

  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("prepare.md"));
          b.addInstruction(
            "The task is an epic, and its task branch is the epic's own existing branch: create none, and report CANNOT when the remote has none. The target branch is the remote's default branch."
          );
          b.addInstruction(epicBranchRule);
          b.addInstruction(
            "Start `Base:` with the target branch's name without the remote: later steps take the target branch from there."
          );
        })
        .addOutcome("DONE", "worktree stands on the epic branch")
    )
  );

  wf.addStep(
    "pr",
    new Step(
      ci
        .slot((b, task) => {
          addTargetBranch(b, task);
          b.addInstruction("The pull request goes from the epic's branch, `Branch:` in the same answer, into the target branch.");
        })
        .addOutcome("PASS", "pull request open and CI green")
        .addOutcome("FAIL", "CI failed on the epic branch")
    )
  );

  wf.addStep(
    "landing",
    new Gate((b, task) => {
      b.addInstruction("Review the pull request from the epic's branch into the target branch and decide whether to land it.");
      addTargetBranch(b, task);
    })
      .addOutcome("LANDED", "pull request merged into the target branch")
      .addOutcome("NEEDS_FIX", "the epic branch needs a fix task first")
      .addOutcome("ABANDONED", "abandon landing the epic")
  );

  wf.addStep(
    "cleanup",
    new Step(
      gitOps
        .slot((b, task) => {
          b.addInstruction(file("cleanup.md"));
          addTargetBranch(b, task);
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
