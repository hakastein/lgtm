"use strict";

const { StateMachine, State, limit, REROUTED } = require("lgtm");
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
  const plan = new StateMachine("plan");
  plan.addState(
    "design",
    new State(
      architect
        .task((b, task) => {
          b.continue(task.lastBrief(architect));
          b.attach(task.answers("design-review"));
          b.attach(task.answers("review-triage"));
          b.attach(task.answers("qa-triage"));
        })
        .addOutcome("DONE", "design is ready for review")
        .addOutcome(REROUTED, "task belongs on another workflow")
    )
  );
  plan.addState(
    "design-review",
    new State(
      lead
        .task((b, task) => b.attach(task.lastAnswer("design")))
        .addOutcome("DONE", "lead review complete"),
      security
        .task((b, task) => {
          b.say("Assignment: assessment");
          b.attach(task.lastAnswer("design"));
        })
        .as("security-assessment")
        .addOutcome("DONE", "security assessment complete")
    )
  );
  plan.addState(
    "approval",
    State.owner("Review the design and design review answers and decide how to proceed.")
      .addOutcome("APPROVED", "design approved; prepare worktree and start build")
      .addOutcome("CHANGES_REQUESTED", "return to architect for design changes")
      .addOutcome("REJECTED", "task rejected; clean up and end")
      .addOutcome(REROUTED, "task belongs on another workflow")
  );
  plan.addState(
    "prepare",
    new State(
      gitOps
        .task((b) => b.read("prepare.md"))
        .addOutcome("DONE", "task branch and worktree are ready")
    )
  );
  plan.addExit("approved");
  plan.addExit("rejected");
  plan.addExit(REROUTED);
  plan.setStartState("design");
  plan.addTransition("design", "design-review", "DONE");
  plan.addTransition("design", REROUTED, REROUTED);
  plan.addTransition("design-review", "approval", "DONE");
  plan.addTransition("approval", "prepare", "APPROVED");
  plan.addTransition("approval", "design", "CHANGES_REQUESTED");
  plan.addTransition("approval", "rejected", "REJECTED");
  plan.addTransition("approval", REROUTED, REROUTED);
  plan.addTransition("prepare", "approved", "DONE");

  const build = new StateMachine("build");
  build.addState(
    "tests",
    new State(
      testWriter
        .task((b, task) => {
          b.attach(task.lastAnswer("design"));
          b.attach(task.lastAnswer("review-triage"));
          b.attach(task.lastAnswer("qa-triage"));
        })
        .addOutcome("DONE", "tests written and committed, existing coverage confirmed, or no observable behaviour to test (no test or commit needed)")
        .addOutcome("DESIGN_DOES_NOT_FIT", "design contradicts the codebase or cannot be tested as written")
    )
  );
  build.addState(
    "development",
    new State(
      developer
        .task((b, task) => {
          b.attach(task.lastAnswer("design"));
          b.attach(task.lastAnswer("tests"));
          b.attach(task.lastAnswer("review-triage"));
          b.attach(task.lastAnswer("qa-triage"));
        })
        .addOutcome("DONE", "implementation complete and tests pass")
        .addOutcome("DESIGN_DOES_NOT_FIT", "design contradicts the codebase or tests")
    )
  );
  build.addState(
    "review",
    new State(
      reviewer
        .task((b, task) => {
          b.say("Assignment: pass: task");
          b.attach(task.lastAnswer("design"));
        })
        .as("task")
        .addOutcome("PASS", "task changes pass review")
        .addOutcome("NEEDS_FIX", "task changes have defects to fix"),
      reviewer
        .task((b, task) => {
          b.say("Assignment: pass: tests");
          b.attach(task.lastAnswer("design"));
        })
        .as("tests")
        .addOutcome("PASS", "tests pass review")
        .addOutcome("NEEDS_FIX", "tests have defects to fix"),
      security
        .task((b, task) => {
          b.say("Assignment: check");
          b.attach(task.lastAnswer("design"));
        })
        .as("security-check")
        .addOutcome("PASS", "security check passed")
        .addOutcome("NEEDS_FIX", "security check found issues"),
      architect
        .task((b, task) => {
          b.say("Assignment: diff check");
          b.attach(task.lastAnswer("design"));
        })
        .as("architect-check")
        .addOutcome("PASS", "diff matches the approved design")
        .addOutcome("NEEDS_FIX", "diff departs from the approved design")
    )
  );
  build.addState(
    "review-triage",
    new State(
      architect
        .task((b, task) => {
          b.continue(task.lastBrief(architect));
          b.read("review-triage.md");
          b.attach(task.answers("review"));
        })
        .addOutcome("FIX", "findings can be fixed in production code alone")
        .addOutcome("FIX_TESTS", "findings require test changes before code changes")
        .addOutcome("REDESIGN", "findings require changing the approved design")
    )
  );
  build.addState(
    "review-gate",
    State.owner("Review findings or loop limit reached; decide the next step.")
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
  build.setStartState("tests");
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

  const verify = new StateMachine("verify");
  verify.addState(
    "qa",
    new State(
      qa
        .task((b, task) => b.attach(task.lastAnswer("design")))
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("FAIL", "a QA scenario failed or QA recorded findings for triage")
    )
  );
  verify.addState(
    "qa-triage",
    new State(
      architect
        .task((b, task) => {
          b.continue(task.lastBrief(architect));
          b.read("qa-triage.md");
          b.attach(task.answers("qa"));
        })
        .addOutcome("PASS", "all QA findings dropped outside scope; ready for release")
        .addOutcome("NEEDS_FIX", "valid defects need rebuilding")
        .addOutcome("NEEDS_DECISION", "doubt or scope question needs owner decision")
    )
  );
  verify.addState(
    "qa-gate",
    State.owner("Review QA findings and decide how to proceed.")
      .addOutcome("PASS", "accept build and move to release")
      .addOutcome("NEEDS_FIX", "send back to build")
      .addOutcome("REDESIGN", "return to architect for redesign")
      .addOutcome("ABANDONED", "abandon task and clean up")
  );
  verify.addExit("verified");
  verify.addExit("failed");
  verify.addExit("redesign");
  verify.addExit("abandoned");
  verify.setStartState("qa");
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

  const release = new StateMachine("release");
  release.addState(
    "ci",
    new State(
      ci
        .task((b) => b.read("minor-fix.md"))
        .addOutcome("PASS", "CI checks passed and branch is ready for landing")
        .addOutcome("FAIL", "CI failed and requires full build cycle")
        .addOutcome("MINOR_FIX", "CI failed with a minor fix that leaves tests and contract unchanged")
        .addOutcome("CONFLICT", "branch conflicts with target branch")
    )
  );
  release.addState(
    "landing",
    State.owner((b) => {
      b.read("minor-fix.md");
      b.say("Review the pull request and decide whether to land or request changes.");
    })
      .addOutcome("LANDED", "pull request merged")
      .addOutcome("MINOR_FIX", "apply minor fix and re-run CI")
      .addOutcome("CONFLICT", "resolve conflicts with target branch")
      .addOutcome("NEEDS_FIX", "send back through full build cycle")
      .addOutcome("REDESIGN", "return to architect for redesign")
      .addOutcome("ABANDONED", "abandon task and clean up")
  );
  release.addState(
    "minor-fix",
    new State(
      developer
        .task((b, task) => {
          b.clearHelpers();
          b.read("minor-fix.md");
          b.attach(task.lastAnswer("ci"));
        })
        .addOutcome("DONE", "minor fix applied and committed locally")
        .addOutcome("NEEDS_FIX", "fix exceeds minor scope and needs full build cycle")
    )
  );
  release.addState(
    "resolve-conflicts",
    new State(
      developer
        .task((b) => {
          b.clearHelpers();
          b.say("Resolve merge conflicts with the target branch.");
        })
        .addOutcome("DONE", "conflicts resolved and committed, or target already merges cleanly")
    )
  );
  release.addExit("landed");
  release.addExit("resolved");
  release.addExit("failed");
  release.addExit("redesign");
  release.addExit("abandoned");
  release.setStartState("ci");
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

  const sm = new StateMachine("task");
  sm.setWorktree(".lgtm/worktrees/{id}");
  sm.addState("plan", plan);
  sm.addState("build", build);
  sm.addState("verify", verify);
  sm.addState("release", release);
  sm.addState(
    "cleanup",
    new State(
      gitOps
        .task((b) => b.read("cleanup.md"))
        .addOutcome("DONE", "worktree and landed branch cleaned up")
    )
  );
  sm.addState(
    "cleanup-rejected",
    new State(
      gitOps
        .task((b) => b.read("cleanup.md"))
        .addOutcome("DONE", "worktree cleaned up for rejected task")
    )
  );
  sm.addState(
    "cleanup-abandoned",
    new State(
      gitOps
        .task((b) => b.read("cleanup.md"))
        .addOutcome("DONE", "worktree cleaned up for abandoned task")
    )
  );
  sm.addExit("done");
  sm.addExit("rejected");
  sm.addExit("abandoned");
  sm.addExit(REROUTED);
  sm.setStartState("plan");

  sm.addTransition("plan", "build", "approved");
  sm.addTransition("plan", "cleanup-rejected", "rejected");
  sm.addTransition("plan", REROUTED, REROUTED);

  sm.addTransition("build", "verify", "reviewed");
  sm.addTransition("build", "plan", "redesign");
  sm.addTransition("build", "cleanup-rejected", "rejected");
  sm.addTransition("build", "cleanup-abandoned", "abandoned");
  sm.addTransition("build", REROUTED, REROUTED);

  sm.addTransition("verify", "release", "verified");
  sm.addTransition("verify", "build", "failed");
  sm.addTransition("verify", "plan", "redesign");
  sm.addTransition("verify", "cleanup-abandoned", "abandoned");

  sm.addTransition("release", "cleanup", "landed");
  sm.addTransition("release", "build", "resolved");
  sm.addTransition("release", "build", "failed");
  sm.addTransition("release", "plan", "redesign");
  sm.addTransition("release", "cleanup-abandoned", "abandoned");

  sm.addTransition("cleanup", "done", "DONE");
  sm.addTransition("cleanup-rejected", "rejected", "DONE");
  sm.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return sm;
};
