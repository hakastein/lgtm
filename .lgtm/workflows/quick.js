"use strict";

const { Workflow, Step, Gate, limit, file } = require("lgtm");
const { epicBranchRule, addTargetBranch, architect, testWriter, developer, llamer, qa, gitOps, ci } = require("./roles");

exports.description = "One task: design, optional tests, code, LLaMer review, QA, a pull request into the branch of its parent epic, or into the default branch when it has none; triage decides what is fixed, doubts go to the owner";

exports.workflow = () => {
  const wf = new Workflow("quick");
  wf.setWorktree(".worktrees/{id}");

  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("prepare.md"));
          b.addInstruction(
            "Determine the target branch from the task: the branch of its parent epic when the tracker or the task's text names one, the remote's default branch otherwise."
          );
          b.addInstruction(epicBranchRule);
          b.addInstruction("When the parent epic has no branch yet, create it from the remote's default branch and push it first.");
          b.addInstruction(
            "Create the task branch from the target branch on the remote. Start `Base:` with the target branch's name without the remote: later steps take the target branch from there."
          );
        })
        .addOutcome("DONE", "task branch and worktree are ready")
    )
  );

  wf.addStep(
    "design",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addAttachment(task.answers("review-triage"));
          b.addAttachment(task.answers("qa-triage"));
        })
        .addOutcome("TESTS", "design is ready and names behaviour that needs new or changed tests")
        .addOutcome("NO_TESTS", "design is ready and existing tests already cover it, or it changes no behaviour a test can observe")
    )
  );

  wf.addStep(
    "tests",
    new Step(
      testWriter
        .slot((b, task) => {
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("review-triage"));
        })
        .addOutcome("DONE", "tests written and committed, or none needed")
        .addOutcome("DESIGN_DOES_NOT_FIT", "design contradicts the codebase or cannot be tested as written")
    )
  );

  wf.addStep(
    "development",
    new Step(
      developer
        .slot((b, task) => {
          addTargetBranch(b, task);
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("review-triage"));
          b.addAttachment(task.lastAnswer("qa-triage"));
          b.addAttachment(task.lastAnswer("pr"));
        })
        .addOutcome("DONE", "implementation complete and tests pass")
        .addOutcome("DESIGN_DOES_NOT_FIT", "design contradicts the codebase or tests")
    )
  );

  wf.addStep(
    "review",
    new Step(
      llamer
        .slot(addTargetBranch)
        .addOutcome("PASS", "LLaMer found nothing")
        .addOutcome("NEEDS_FIX", "LLaMer reported findings")
    )
  );

  wf.addStep(
    "review-triage",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addInstruction(file(".lgtm/workflows/review-triage-scope.md"));
          addTargetBranch(b, task);
          b.addAttachment(task.answers("review"));
        })
        .addOutcome("PASS", "every finding is dropped")
        .addOutcome("FIX", "findings to fix in production code")
        .addOutcome("FIX_TESTS", "findings to fix in tests first")
        .addOutcome("NEEDS_DECISION", "a finding the task and design do not settle; the owner decides")
    )
  );

  wf.addStep(
    "review-gate",
    new Gate("Review findings, triage doubts, or the fix-round limit; decide the next step.")
      .addOutcome("PASS", "accept the code as it is and go to QA")
      .addOutcome("FIX", "send the named findings to development")
      .addOutcome("FIX_TESTS", "send the named findings to the test writer")
      .addOutcome("REDESIGN", "return to the architect")
      .addOutcome("ABANDONED", "abandon the task")
  );

  wf.addStep(
    "qa",
    new Step(
      qa
        .slot((b, task) => b.addAttachment(task.lastAnswer("design")))
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("FAIL", "a scenario failed or QA recorded findings")
    )
  );

  wf.addStep(
    "qa-triage",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addInstruction(file("qa-triage.md"));
          b.addAttachment(task.answers("qa"));
        })
        .addOutcome("PASS", "every QA finding is dropped")
        .addOutcome("NEEDS_FIX", "defects of the task to fix")
        .addOutcome("NEEDS_DECISION", "a finding the task and design do not settle; the owner decides")
    )
  );

  wf.addStep(
    "qa-gate",
    new Gate("QA findings, triage doubts, or the fix-round limit; decide the next step.")
      .addOutcome("PASS", "accept the build and open the pull request")
      .addOutcome("FIX", "send the named defects to development")
      .addOutcome("REDESIGN", "return to the architect")
      .addOutcome("ABANDONED", "abandon the task")
  );

  wf.addStep(
    "pr",
    new Step(
      ci
        .slot((b, task) => {
          b.addInstruction(file("minor-fix.md"));
          addTargetBranch(b, task);
          b.addInstruction("The pull request goes into the target branch.");
        })
        .addOutcome("PASS", "pull request open and CI green")
        .addOutcome("FAIL", "CI failed on the branch")
    )
  );

  wf.addStep(
    "landing",
    new Gate((b, task) => {
      b.addInstruction("Review the pull request into the target branch and decide whether to land it.");
      addTargetBranch(b, task);
    })
      .addOutcome("LANDED", "pull request merged into the target branch")
      .addOutcome("FIX", "send the named remarks to development")
      .addOutcome("ABANDONED", "abandon the task")
  );

  wf.addStep(
    "cleanup",
    new Step(
      gitOps
        .slot((b, task) => {
          b.addInstruction(file("cleanup.md"));
          addTargetBranch(b, task);
        })
        .addOutcome("DONE", "worktree and landed task branch cleaned up")
    )
  );

  wf.addExit("done");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "design", "DONE");

  wf.addTransition("design", "tests", "TESTS");
  wf.addTransition("design", "development", "NO_TESTS");

  wf.addTransition("tests", "development", "DONE");
  wf.addTransition("tests", "review-gate", "DESIGN_DOES_NOT_FIT");

  wf.addTransition("development", "review", "DONE");
  wf.addTransition("development", "review-gate", "DESIGN_DOES_NOT_FIT");

  wf.addTransition("review", "qa", "PASS");
  wf.addTransition("review", "review-triage", "NEEDS_FIX");

  wf.addTransition("review-triage", "qa", "PASS");
  wf.addTransition("review-triage", "development", "FIX", limit(2));
  wf.addTransition("review-triage", "review-gate", "FIX");
  wf.addTransition("review-triage", "tests", "FIX_TESTS", limit(1));
  wf.addTransition("review-triage", "review-gate", "FIX_TESTS");
  wf.addTransition("review-triage", "review-gate", "NEEDS_DECISION");

  wf.addTransition("review-gate", "qa", "PASS");
  wf.addTransition("review-gate", "development", "FIX");
  wf.addTransition("review-gate", "tests", "FIX_TESTS");
  wf.addTransition("review-gate", "design", "REDESIGN");
  wf.addTransition("review-gate", "abandoned", "ABANDONED");

  wf.addTransition("qa", "pr", "PASS");
  wf.addTransition("qa", "qa-triage", "FAIL");

  wf.addTransition("qa-triage", "pr", "PASS");
  wf.addTransition("qa-triage", "development", "NEEDS_FIX", limit(1));
  wf.addTransition("qa-triage", "qa-gate", "NEEDS_FIX");
  wf.addTransition("qa-triage", "qa-gate", "NEEDS_DECISION");

  wf.addTransition("qa-gate", "pr", "PASS");
  wf.addTransition("qa-gate", "development", "FIX");
  wf.addTransition("qa-gate", "design", "REDESIGN");
  wf.addTransition("qa-gate", "abandoned", "ABANDONED");

  wf.addTransition("pr", "landing", "PASS");
  wf.addTransition("pr", "development", "FAIL", limit(1));
  wf.addTransition("pr", "landing", "FAIL");

  wf.addTransition("landing", "cleanup", "LANDED");
  wf.addTransition("landing", "development", "FIX");
  wf.addTransition("landing", "abandoned", "ABANDONED");

  wf.addTransition("cleanup", "done", "DONE");

  return wf;
};
