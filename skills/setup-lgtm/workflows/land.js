"use strict";

const { Workflow, Step, Gate, file } = require("lgtm");
const { architect, security, gitOps, qa, ci } = require("./roles");

exports.description =
  "Land a parent item, such as an epic, with the item itself as the task: once every ticket of it has merged into its branch, QA, design and security checks of the whole, and a pull request from that branch into the default branch for the owner";

exports.workflow = () => {
  const wf = new Workflow("land");
  wf.setWorktree(".lgtm/worktrees/{id}");

  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("prepare.md"));
          b.addInstruction(
            "The task branch is the existing branch of the parent item, the one its tickets merged into: create none, and report CANNOT when the remote has none. Bring the local branch to the head of the remote one before you answer: the tasks merged there. The target branch is the remote's default branch."
          );
        })
        .addOutcome("DONE", "worktree stands on the parent branch")
    )
  );
  wf.addStep(
    "verify",
    new Step(
      qa
        .slot()
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("NEEDS_FIX", "a scenario failed or QA recorded findings"),
      architect
        .slot("Assignment: diff check")
        .as("architect-check")
        .addOutcome("PASS", "the merged tickets add up to what the parent item asks")
        .addOutcome("NEEDS_FIX", "the merged tickets miss or contradict what the parent item asks"),
      security
        .slot("Assignment: check")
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
          b.addInstruction(file("qa-triage.md"));
          b.addInstruction(
            "Judge the findings of `architect-check` and `security-check` the same way."
          );
          b.addAttachment(task.answers("verify"));
        })
        .addOutcome("PASS", "every finding is dropped")
        .addOutcome("NEEDS_FIX", "defects to fix")
        .addOutcome("NEEDS_DECISION", "a finding the design does not settle; the owner decides")
    )
  );
  wf.addStep(
    "triage-gate",
    new Gate((b, task) => {
      b.addInstruction("Decide the findings the design does not settle. A defect the triage confirmed is still to fix, unless the owner accepts it too.");
      b.addAttachment(task.lastAnswer("triage"));
    })
      .addOutcome("PASS", "nothing is left to fix; open the pull request")
      .addOutcome("NEEDS_FIX", "the confirmed defects and the ones the owner named are fixed by tasks of their own first")
      .addOutcome("ABANDONED", "the parent branch does not land")
  );
  wf.addStep(
    "ci",
    new Step(
      ci
        .slot((b, task) => {
          b.addInstruction(
            "The pull request goes from the parent branch, `Branch:` in the attached answer of `prepare`, into the target branch, `Base:` in the same answer. Report every failing check and conflict."
          );
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .addOutcome("PASS", "CI checks passed and the branch merges cleanly")
        .addOutcome("NEEDS_FIX", "CI failed or the branch conflicts with the target branch")
    )
  );
  wf.addStep(
    "landing",
    new Gate((b, task) => {
      b.addInstruction("Review the pull request of the whole change and decide whether to land it.");
      b.addAttachment(task.lastAnswer("ci"));
      b.addAttachment(task.answers("verify"));
      b.addAttachment(task.lastAnswer("triage"));
    })
      .addOutcome("LANDED", "pull request merged")
      .addOutcome("NEEDS_FIX", "the named remarks are fixed by tasks of their own first")
      .addOutcome("ABANDONED", "the parent branch does not land")
  );
  wf.addStep(
    "fix-tasks",
    new Step(
      architect
        .slot((b, task) => {
          b.addInstruction(file("fix-tasks.md"));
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
    new Step(gitOps.slot((b) => b.addInstruction(file("cleanup.md"))).addOutcome("DONE", meaning));
  wf.addStep("cleanup", cleanup("worktree and landed parent branch cleaned up"));
  wf.addStep("cleanup-needs-fix", cleanup("worktree removed, parent branch kept for the fix tasks"));
  wf.addStep("cleanup-abandoned", cleanup("worktree cleaned up for the abandoned change"));

  wf.addExit("done");
  wf.addExit("needs-fix");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "verify", "DONE");
  wf.addTransition("verify", "ci", (r) => r.all("PASS"), "PASS");
  wf.addTransition("verify", "triage", (r) => r.any("NEEDS_FIX"), "NEEDS_FIX");
  wf.addTransition("triage", "ci", "PASS");
  wf.addTransition("triage", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("triage", "triage-gate", "NEEDS_DECISION");
  wf.addTransition("triage-gate", "ci", "PASS");
  wf.addTransition("triage-gate", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("triage-gate", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("ci", "landing", "PASS");
  wf.addTransition("ci", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("landing", "cleanup", "LANDED");
  wf.addTransition("landing", "fix-tasks", "NEEDS_FIX");
  wf.addTransition("landing", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("cleanup", "done", "DONE");
  wf.addTransition("fix-tasks", "cleanup-needs-fix", "DONE");
  wf.addTransition("cleanup-needs-fix", "needs-fix", "DONE");
  wf.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return wf;
};
