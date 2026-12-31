"use strict";

const { Workflow, Step, Gate, file } = require("lgtm");
const { architect, security, gitOps, qa, ci } = require("./roles");

const ownBranch = (task) => task.history.filter((h) => h.step === "prepare").at(-1)?.outcome === "OWN_BRANCH";

const mergedDiff =
  "The diff is the merge commits of the tickets, listed in the attached answer of `prepare`; judge what they add up to at `HEAD`.";

exports.description =
  "Accept a parent item, such as an epic, with the item itself as the task, once all its tickets have merged: QA and a check of the whole, then the owner's decision; a parent item with a branch of its own also gets its pull request into the default branch";

exports.workflow = () => {
  const wf = new Workflow("acceptance");
  wf.setWorktree(".lgtm/worktrees/{id}");

  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("tasks/prepare.md"));
          b.addInstruction(
            "The tickets of the parent item merged into the remote's default branch, unless the item says that they share a branch of their own. This task has no branch of its own: where the task says the task branch, take the head of the branch the tickets merged into. Put the worktree on it: on a branch of their own, bring the local one to the remote head, with the default branch as the target branch; on the default branch, detach at its remote head and change nothing. Add to your answer `Merged into: <branch without the remote>` and the merge commit of every ticket. Report CANNOT when a branch the item names is missing."
          );
        })
        .addOutcome("DEFAULT_BRANCH", "the tickets are in the default branch, and the worktree stands on it")
        .addOutcome("OWN_BRANCH", "the tickets are in a branch of their own, and the worktree stands on it")
    )
  );
  wf.addStep(
    "verify",
    new Step(
      qa
        .slot((b, task) => {
          b.addInstruction(file("tasks/qa.md"));
          b.addInstruction(
            "The scenarios are the parent item's: walk every acceptance criterion and every goal it names from end to end, across the tickets that deliver it. The answers of the tickets tell how to reach each part."
          );
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("NEEDS_FIX", "a scenario failed or QA recorded findings"),
      architect
        .slot((b, task) => {
          b.addInstruction(file("templates/findings.md"));
          b.addInstruction(mergedDiff);
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .as("architect-check")
        .addOutcome("PASS", "the merged tickets add up to what the parent item asks")
        .addOutcome("NEEDS_FIX", "the merged tickets miss or contradict what the parent item asks"),
      security
        .slot((b, task) => {
          b.addInstruction(file("tasks/threat-check.md"));
          b.addInstruction(file("templates/findings.md"));
          b.addInstruction(mergedDiff);
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .as("security-check")
        .addOutcome("PASS", "every measure of the assessment is in place")
        .addOutcome("NEEDS_FIX", "a measure is missing or the diff opens a threat")
    )
  );
  wf.addStep(
    "triage",
    new Step(
      architect
        .slot((b, task) => {
          b.addInstruction(file("tasks/triage.md"));
          b.addInstruction(
            "Judge the findings of `architect-check` and `security-check` the same way."
          );
          b.addAttachment(task.answers("verify"));
        })
        .addOutcome("PASS", "every finding is dropped")
        .addOutcome("NEEDS_FIX", "defects to fix")
        .addOutcome("NEEDS_DECISION", "a finding the texts do not settle; the owner decides")
    )
  );
  wf.addStep(
    "triage-gate",
    new Gate((b, task) => {
      b.addInstruction("Decide the findings the texts do not settle. A defect the triage confirmed is still to fix, unless the owner accepts it too.");
      b.addAttachment(task.lastAnswer("triage"));
    })
      .addOutcome("PASS", "nothing is left to fix")
      .addOutcome("NEEDS_FIX", "the confirmed defects and the ones the owner named are fixed by tasks of their own first")
      .addOutcome("ABANDONED", "the parent item is dropped")
  );
  wf.addStep(
    "ci",
    new Step(
      ci
        .slot((b, task) => {
          b.addInstruction(file("tasks/ci.md"));
          b.addInstruction(
            "The pull request goes from the branch of the parent item, `Branch:` in the attached answer of `prepare`, into the target branch, `Base:` in the same answer. Report every failing check and conflict."
          );
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .addOutcome("PASS", "CI checks passed and the branch merges cleanly")
        .addOutcome("NEEDS_FIX", "CI failed or the branch conflicts with the target branch")
    )
  );
  wf.addStep(
    "decision",
    new Gate((b, task) => {
      b.addInstruction("The owner decides on the whole: say what the parent item asked for, what QA saw working, and what the triage dropped. With a branch of its own, bring the pull request; its merge is part of the decision.");
      b.addAttachment(task.lastAnswer("ci"));
      b.addAttachment(task.answers("verify"));
      b.addAttachment(task.lastAnswer("triage"));
    })
      .addOutcome("ACCEPTED", "the whole does what was asked and is ready for a release; the pull request, when there is one, is merged")
      .addOutcome("NEEDS_FIX", "the named remarks are fixed by tasks of their own first")
      .addOutcome("ABANDONED", "the parent item is dropped")
  );
  wf.addStep(
    "fix-tasks",
    new Step(
      architect
        .slot((b, task) => {
          b.addInstruction(file("tasks/fix-tasks.md"));
          const last = task.history.at(-1);
          if (last) b.addInstruction(`Sent here by: ${last.step}`);
          b.addAttachment(task.lastAnswer("prepare"));
          b.addAttachment(task.lastAnswer("triage"));
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("DONE", "every fix is a task of its own")
    )
  );
  const cleanup = (meaning) =>
    new Step(
      gitOps
        .slot((b, task) => {
          b.addInstruction(file("tasks/cleanup.md"));
          b.addInstruction(
            "The attached answer of `prepare` says where the worktree stands. Detached at a commit of the default branch, it is this task's own: remove it when it is clean; there is no branch to clean up."
          );
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .addOutcome("DONE", meaning)
    );
  wf.addStep("cleanup", cleanup("worktree cleaned up, and the merged branch of the parent item when it had one"));
  wf.addStep("cleanup-needs-fix", cleanup("worktree removed; a branch of the parent item stays for the fix tasks"));
  wf.addStep("cleanup-abandoned", cleanup("worktree cleaned up for the abandoned change"));

  wf.addExit("done");
  wf.addExit("needs-fix");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "verify", "DEFAULT_BRANCH");
  wf.addTransition("prepare", "verify", "OWN_BRANCH");
  wf.addTransition("verify", "ci", (r) => r.all("PASS"), "PASS", ownBranch);
  wf.addTransition("verify", "decision", (r) => r.all("PASS"), "PASS");
  wf.addTransition("verify", "triage", (r) => r.any("NEEDS_FIX"), "NEEDS_FIX");
  wf.addTransition("triage", "ci", "PASS", ownBranch);
  wf.addTransition("triage", "decision", "PASS");
  wf.addTransition("triage", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("triage", "triage-gate", "NEEDS_DECISION");
  wf.addTransition("triage-gate", "ci", "PASS", ownBranch);
  wf.addTransition("triage-gate", "decision", "PASS");
  wf.addTransition("triage-gate", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("triage-gate", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("ci", "decision", "PASS");
  wf.addTransition("ci", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("decision", "cleanup", "ACCEPTED");
  wf.addTransition("decision", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("decision", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("cleanup", "done", "DONE");
  wf.addTransition("fix-tasks", "cleanup-needs-fix", "DONE");
  wf.addTransition("cleanup-needs-fix", "needs-fix", "DONE");
  wf.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return wf;
};
