"use strict";

const { Workflow, Step, Gate, limit, file, REROUTED } = require("lgtm");
const {
  architect,
  lead,
  security,
  gitOps,
  testWriter,
  developer,
  reviewer,
  qa,
  ci,
} = require("./roles");

exports.description = "Full SDLC task workflow: design, design review, TDD tests, development, review, QA, CI, landing, and cleanup";

exports.workflow = () => {
  const plan = new Workflow("plan");
  plan.addStep(
    "design",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addAttachment(task.answers("design-review"));
          b.addAttachment(task.answers("review-triage"));
          b.addAttachment(task.answers("qa-triage"));
        })
        .addOutcome("DONE", "design is ready for review")
        .addOutcome(REROUTED, "task belongs on another workflow")
    )
  );
  plan.addStep(
    "design-review",
    new Step(
      lead
        .slot((b, task) => b.addAttachment(task.lastAnswer("design")))
        .addOutcome("DONE", "lead review complete"),
      security
        .slot((b, task) => {
          b.addInstruction("Assignment: assessment");
          b.addAttachment(task.lastAnswer("design"));
        })
        .as("security-assessment")
        .addOutcome("DONE", "security assessment complete")
    )
  );
  plan.addStep(
    "approval",
    new Gate("Review the design and design review answers and decide how to proceed.")
      .addOutcome("APPROVED", "design approved; prepare worktree and start build")
      .addOutcome("CHANGES_REQUESTED", "return to architect for design changes")
      .addOutcome("REJECTED", "task rejected; clean up and end")
      .addOutcome(REROUTED, "task belongs on another workflow")
  );
  plan.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => b.addInstruction(file("prepare.md")))
        .addOutcome("DONE", "task branch and worktree are ready")
    )
  );
  plan.addExit("approved");
  plan.addExit("rejected");
  plan.addExit(REROUTED);
  plan.setStartStep("design");
  plan.addTransition("design", "design-review", "DONE");
  plan.addTransition("design", REROUTED, REROUTED);
  plan.addTransition("design-review", "approval", "DONE");
  plan.addTransition("approval", "prepare", "APPROVED");
  plan.addTransition("approval", "design", "CHANGES_REQUESTED");
  plan.addTransition("approval", "rejected", "REJECTED");
  plan.addTransition("approval", REROUTED, REROUTED);
  plan.addTransition("prepare", "approved", "DONE");

  const build = new Workflow("build");
  build.addStep(
    "tests",
    new Step(
      testWriter
        .slot((b, task) => {
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("review-triage"));
          b.addAttachment(task.lastAnswer("qa-triage"));
        })
        .addOutcome("DONE", "tests written and committed, existing coverage confirmed, or no observable behaviour to test (no test or commit needed)")
        .addOutcome("DESIGN_DOES_NOT_FIT", "design contradicts the codebase or cannot be tested as written")
    )
  );
  build.addStep(
    "development",
    new Step(
      developer
        .slot((b, task) => {
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("review-triage"));
          b.addAttachment(task.lastAnswer("qa-triage"));
        })
        .addOutcome("DONE", "implementation complete and tests pass")
        .addOutcome("DESIGN_DOES_NOT_FIT", "design contradicts the codebase or tests")
    )
  );
  build.addStep(
    "review",
    new Step(
      reviewer
        .slot((b, task) => {
          b.addInstruction("Assignment: pass: task");
          b.addAttachment(task.lastAnswer("design"));
        })
        .as("task")
        .addOutcome("PASS", "task changes pass review")
        .addOutcome("NEEDS_FIX", "task changes have defects to fix"),
      reviewer
        .slot((b, task) => {
          b.addInstruction("Assignment: pass: tests");
          b.addAttachment(task.lastAnswer("design"));
        })
        .as("tests")
        .addOutcome("PASS", "tests pass review")
        .addOutcome("NEEDS_FIX", "tests have defects to fix"),
      security
        .slot((b, task) => {
          b.addInstruction("Assignment: check");
          b.addAttachment(task.lastAnswer("design"));
        })
        .as("security-check")
        .addOutcome("PASS", "security check passed")
        .addOutcome("NEEDS_FIX", "security check found issues"),
      architect
        .slot((b, task) => {
          b.addInstruction("Assignment: diff check");
          b.addAttachment(task.lastAnswer("design"));
        })
        .as("architect-check")
        .addOutcome("PASS", "diff matches the approved design")
        .addOutcome("NEEDS_FIX", "diff departs from the approved design")
    )
  );
  build.addStep(
    "review-triage",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addInstruction(file("review-triage.md"));
          b.addAttachment(task.answers("review"));
        })
        .addOutcome("FIX", "findings can be fixed in production code alone")
        .addOutcome("FIX_TESTS", "findings require test changes before code changes")
        .addOutcome("REDESIGN", "findings require changing the approved design")
    )
  );
  build.addStep(
    "review-gate",
    new Gate("Review findings or loop limit reached; decide the next step.")
      .addOutcome("PASS", "accept the current build and proceed to QA")
      .addOutcome("NEEDS_FIX", "send back to development")
      .addOutcome("FIX_TESTS", "send back to test-writer")
      .addOutcome("REDESIGN", "return to architect for redesign")
      .addOutcome("REJECTED", "reject task and clean up")
      .addOutcome("ABANDONED", "abandon task and clean up")
      .addOutcome(REROUTED, "task belongs on another workflow")
  );
  build.addExit("reviewed");
  build.addExit("redesign");
  build.addExit("rejected");
  build.addExit("abandoned");
  build.addExit(REROUTED);
  build.setStartStep("tests");
  build.addTransition("tests", "development", "DONE");
  build.addTransition("tests", "review-gate", "DESIGN_DOES_NOT_FIT");
  build.addTransition("development", "review", "DONE");
  build.addTransition("development", "review-gate", "DESIGN_DOES_NOT_FIT");
  build.addTransition("review", "reviewed", (r) => r.all("PASS"), "PASS");
  build.addTransition("review", "review-triage", (r) => r.any("NEEDS_FIX"), "NEEDS_FIX");
  build.addTransition("review-triage", "development", "FIX", limit(3));
  build.addTransition("review-triage", "review-gate", "FIX");
  build.addTransition("review-triage", "tests", "FIX_TESTS", limit(3));
  build.addTransition("review-triage", "review-gate", "FIX_TESTS");
  build.addTransition("review-triage", "review-gate", "REDESIGN");
  build.addTransition("review-gate", "reviewed", "PASS");
  build.addTransition("review-gate", "development", "NEEDS_FIX");
  build.addTransition("review-gate", "tests", "FIX_TESTS");
  build.addTransition("review-gate", "redesign", "REDESIGN");
  build.addTransition("review-gate", "rejected", "REJECTED");
  build.addTransition("review-gate", "abandoned", "ABANDONED");
  build.addTransition("review-gate", REROUTED, REROUTED);

  const verify = new Workflow("verify");
  verify.addStep(
    "qa",
    new Step(
      qa
        .slot((b, task) => b.addAttachment(task.lastAnswer("design")))
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("FAIL", "a QA scenario failed or QA recorded findings for triage")
    )
  );
  verify.addStep(
    "qa-triage",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addInstruction(file("qa-triage.md"));
          b.addAttachment(task.answers("qa"));
        })
        .addOutcome("PASS", "all QA findings dropped outside scope; ready for release")
        .addOutcome("NEEDS_FIX", "valid defects need rebuilding")
        .addOutcome("NEEDS_DECISION", "doubt or scope question needs owner decision")
    )
  );
  verify.addStep(
    "qa-gate",
    new Gate("Review QA findings and decide how to proceed.")
      .addOutcome("PASS", "accept build and move to release")
      .addOutcome("NEEDS_FIX", "send back to build")
      .addOutcome("REDESIGN", "return to architect for redesign")
      .addOutcome("ABANDONED", "abandon task and clean up")
  );
  verify.addExit("verified");
  verify.addExit("failed");
  verify.addExit("redesign");
  verify.addExit("abandoned");
  verify.setStartStep("qa");
  verify.addTransition("qa", "verified", "PASS");
  verify.addTransition("qa", "qa-triage", "FAIL");
  verify.addTransition("qa-triage", "verified", "PASS");
  verify.addTransition("qa-triage", "failed", "NEEDS_FIX", limit(3));
  verify.addTransition("qa-triage", "qa-gate", "NEEDS_FIX");
  verify.addTransition("qa-triage", "qa-gate", "NEEDS_DECISION");
  verify.addTransition("qa-gate", "verified", "PASS");
  verify.addTransition("qa-gate", "failed", "NEEDS_FIX");
  verify.addTransition("qa-gate", "redesign", "REDESIGN");
  verify.addTransition("qa-gate", "abandoned", "ABANDONED");

  const release = new Workflow("release");
  release.addStep(
    "ci",
    new Step(
      ci
        .slot((b) => b.addInstruction(file("minor-fix.md")))
        .addOutcome("PASS", "CI checks passed and branch is ready for landing")
        .addOutcome("FAIL", "CI failed and requires full build cycle")
        .addOutcome("MINOR_FIX", "CI failed with a minor fix that leaves tests and contract unchanged")
        .addOutcome("CONFLICT", "branch conflicts with target branch")
    )
  );
  release.addStep(
    "landing",
    new Gate((b) => {
      b.addInstruction(file("minor-fix.md"));
      b.addInstruction("Review the pull request and decide whether to land or request changes.");
    })
      .addOutcome("LANDED", "pull request merged")
      .addOutcome("MINOR_FIX", "apply minor fix and re-run CI")
      .addOutcome("CONFLICT", "resolve conflicts with target branch")
      .addOutcome("NEEDS_FIX", "send back through full build cycle")
      .addOutcome("REDESIGN", "return to architect for redesign")
      .addOutcome("ABANDONED", "abandon task and clean up")
  );
  release.addStep(
    "minor-fix",
    new Step(
      developer
        .slot((b, task) => {
          b.clearHelpers();
          b.addInstruction(file("minor-fix.md"));
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("DONE", "minor fix applied and committed locally")
        .addOutcome("NEEDS_FIX", "fix exceeds minor scope and needs full build cycle")
    )
  );
  release.addStep(
    "resolve-conflicts",
    new Step(
      developer
        .slot((b) => {
          b.clearHelpers();
          b.addInstruction("Resolve merge conflicts with the target branch.");
        })
        .addOutcome("DONE", "conflicts resolved and committed, or target already merges cleanly")
    )
  );
  release.addExit("landed");
  release.addExit("resolved");
  release.addExit("failed");
  release.addExit("redesign");
  release.addExit("abandoned");
  release.setStartStep("ci");
  release.addTransition("ci", "landing", "PASS");
  release.addTransition("ci", "failed", "FAIL", limit(3));
  release.addTransition("ci", "landing", "FAIL");
  release.addTransition("ci", "minor-fix", "MINOR_FIX", limit(2));
  release.addTransition("ci", "landing", "MINOR_FIX");
  release.addTransition("ci", "resolve-conflicts", "CONFLICT", limit(3));
  release.addTransition("ci", "landing", "CONFLICT");
  release.addTransition("landing", "landed", "LANDED");
  release.addTransition("landing", "minor-fix", "MINOR_FIX");
  release.addTransition("landing", "resolve-conflicts", "CONFLICT");
  release.addTransition("landing", "failed", "NEEDS_FIX");
  release.addTransition("landing", "redesign", "REDESIGN");
  release.addTransition("landing", "abandoned", "ABANDONED");
  release.addTransition("minor-fix", "ci", "DONE");
  release.addTransition("minor-fix", "failed", "NEEDS_FIX");
  release.addTransition("resolve-conflicts", "resolved", "DONE");

  const wf = new Workflow("task");
  wf.setWorktree(".lgtm/worktrees/{id}");
  wf.addStep("plan", plan);
  wf.addStep("build", build);
  wf.addStep("verify", verify);
  wf.addStep("release", release);
  wf.addStep(
    "cleanup",
    new Step(
      gitOps
        .slot((b) => b.addInstruction(file("cleanup.md")))
        .addOutcome("DONE", "worktree and landed branch cleaned up")
    )
  );
  wf.addStep(
    "cleanup-rejected",
    new Step(
      gitOps
        .slot((b) => b.addInstruction(file("cleanup.md")))
        .addOutcome("DONE", "worktree cleaned up for rejected task")
    )
  );
  wf.addStep(
    "cleanup-abandoned",
    new Step(
      gitOps
        .slot((b) => b.addInstruction(file("cleanup.md")))
        .addOutcome("DONE", "worktree cleaned up for abandoned task")
    )
  );
  wf.addExit("done");
  wf.addExit("rejected");
  wf.addExit("abandoned");
  wf.addExit(REROUTED);
  wf.setStartStep("plan");

  wf.addTransition("plan", "build", "approved");
  wf.addTransition("plan", "cleanup-rejected", "rejected");
  wf.addTransition("plan", REROUTED, REROUTED);

  wf.addTransition("build", "verify", "reviewed");
  wf.addTransition("build", "plan", "redesign");
  wf.addTransition("build", "cleanup-rejected", "rejected");
  wf.addTransition("build", "cleanup-abandoned", "abandoned");
  wf.addTransition("build", REROUTED, REROUTED);

  wf.addTransition("verify", "release", "verified");
  wf.addTransition("verify", "build", "failed");
  wf.addTransition("verify", "plan", "redesign");
  wf.addTransition("verify", "cleanup-abandoned", "abandoned");

  wf.addTransition("release", "cleanup", "landed");
  wf.addTransition("release", "build", "resolved");
  wf.addTransition("release", "build", "failed");
  wf.addTransition("release", "plan", "redesign");
  wf.addTransition("release", "cleanup-abandoned", "abandoned");

  wf.addTransition("cleanup", "done", "DONE");
  wf.addTransition("cleanup-rejected", "rejected", "DONE");
  wf.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return wf;
};
