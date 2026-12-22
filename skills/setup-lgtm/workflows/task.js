"use strict";

const { Workflow, Step, Gate, limit, file } = require("lgtm");
const { architect, gitOps, testWriter, developer, reviewer, ci } = require("./roles");

exports.description =
  "Build one bite-sized task of an approved breakdown: tests, code, one review, CI, merge into the target branch its text names; the owner is asked only when it gets stuck; for changes the owner accepts as a whole, by what they do";

exports.workflow = () => {
  const build = new Workflow("build");
  build.addStep(
    "development",
    new Step(
      developer
        .slot((b, task) => {
          b.resume(developer);
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("review-triage"));
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("DONE", "the task is implemented and the checks pass")
        .addOutcome("TESTS_DO_NOT_FIT", "a test contradicts the task or cannot pass without a special case")
        .addOutcome("TASK_DOES_NOT_FIT", "the task contradicts the codebase, leaves a choice open or is not bite-sized")
    )
  );
  build.addStep(
    "review",
    new Step(
      reviewer
        .slot((b, task) => {
          b.addInstruction("Assignment: pass: task");
          b.addAttachment(task.lastAnswer("review-triage"));
        })
        .as("task")
        .addOutcome("PASS", "no BLOCKING finding; MINOR findings stay in the answer")
        .addOutcome("NEEDS_FIX", "at least one BLOCKING finding"),
      reviewer
        .slot((b, task) => {
          b.addInstruction("Assignment: pass: tests");
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("review-triage"));
        })
        .as("tests")
        .addOutcome("PASS", "no BLOCKING finding; MINOR findings stay in the answer")
        .addOutcome("NEEDS_FIX", "at least one BLOCKING finding")
    )
  );
  build.addStep(
    "review-triage",
    new Step(
      architect
        .slot((b, task) => {
          b.addInstruction(file("review-triage.md"));
          b.addAttachment(task.answers("review"));
          b.addAttachment(task.answers("review-triage"));
        })
        .addOutcome("PASS", "every finding is dropped")
        .addOutcome("FIX", "findings to fix in production code")
        .addOutcome("FIX_TESTS", "findings to fix in tests first")
        .addOutcome("NEEDS_DECISION", "a finding the task does not settle; the owner decides")
    )
  );
  build.addExit("reviewed");
  build.addExit("retest");
  build.addExit("stuck");
  build.setStartStep("development");
  build.addTransition("development", "review", "DONE");
  build.addTransition("development", "retest", "TESTS_DO_NOT_FIT", limit(1));
  build.addTransition("development", "stuck", "TESTS_DO_NOT_FIT");
  build.addTransition("development", "stuck", "TASK_DOES_NOT_FIT");
  build.addTransition("review", "reviewed", (r) => r.all("PASS"), "PASS");
  build.addTransition("review", "review-triage", (r) => r.any("NEEDS_FIX"), "NEEDS_FIX");
  build.addTransition("review-triage", "reviewed", "PASS");
  build.addTransition("review-triage", "development", "FIX", limit(1));
  build.addTransition("review-triage", "stuck", "FIX");
  build.addTransition("review-triage", "retest", "FIX_TESTS", limit(1));
  build.addTransition("review-triage", "stuck", "FIX_TESTS");
  build.addTransition("review-triage", "stuck", "NEEDS_DECISION");

  const release = new Workflow("release");
  release.addStep(
    "ci",
    new Step(
      ci
        .slot((b, task) => {
          b.addInstruction(file("minor-fix.md"));
          b.addInstruction("The pull request goes into the target branch, `Base:` in the attached answer of `prepare`.");
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .addOutcome("PASS", "CI checks passed and the branch merges cleanly")
        .addOutcome("MINOR_FIX", "CI failed with a minor fix that leaves tests and contract unchanged")
        .addOutcome("FAIL", "CI failed and the code needs a fix")
        .addOutcome("CONFLICT", "the branch conflicts with the target branch")
    )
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
        .addOutcome("NEEDS_FIX", "the fix exceeds minor scope")
    )
  );
  release.addStep(
    "merge",
    new Step(
      gitOps
        .slot((b, task) => {
          b.addInstruction(
            "Merge the task's pull request into the target branch, `Base:` in the attached answer of `prepare`, by the repository's convention. When the target branch is the remote's default branch or its protection asks for a person, merge nothing and leave it to the owner."
          );
          b.addAttachment(task.lastAnswer("prepare"));
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("MERGED", "the pull request is merged into the target branch")
        .addOutcome("OWNER_MERGES", "the target branch takes merges from the owner only")
        .addOutcome("CONFLICT", "the target branch moved and the branch conflicts with it")
    )
  );
  release.addStep(
    "landing",
    new Gate((b, task) => {
      b.addInstruction(file("minor-fix.md"));
      b.addInstruction("Review the pull request and decide whether to land it.");
      b.addAttachment(task.lastAnswer("ci"));
      b.addAttachment(task.answers("review"));
    })
      .addOutcome("LANDED", "pull request merged")
      .addOutcome("MINOR_FIX", "apply a minor fix and re-run CI")
      .addOutcome("NEEDS_FIX", "send the named remarks to development")
      .addOutcome("ABANDONED", "drop the task")
  );
  release.addExit("landed");
  release.addExit("rework");
  release.addExit("stuck");
  release.addExit("abandoned");
  release.setStartStep("ci");
  release.addTransition("ci", "merge", "PASS");
  release.addTransition("ci", "minor-fix", "MINOR_FIX", limit(2));
  release.addTransition("ci", "stuck", "MINOR_FIX");
  release.addTransition("ci", "rework", "FAIL", limit(1));
  release.addTransition("ci", "stuck", "FAIL");
  release.addTransition("ci", "rework", "CONFLICT", limit(2));
  release.addTransition("ci", "stuck", "CONFLICT");
  release.addTransition("minor-fix", "ci", "DONE");
  release.addTransition("minor-fix", "rework", "NEEDS_FIX");
  release.addTransition("merge", "landed", "MERGED");
  release.addTransition("merge", "landing", "OWNER_MERGES");
  release.addTransition("merge", "ci", "CONFLICT", limit(2));
  release.addTransition("merge", "stuck", "CONFLICT");
  release.addTransition("landing", "landed", "LANDED");
  release.addTransition("landing", "minor-fix", "MINOR_FIX");
  release.addTransition("landing", "rework", "NEEDS_FIX");
  release.addTransition("landing", "abandoned", "ABANDONED");

  const wf = new Workflow("task");
  wf.setWorktree(".lgtm/worktrees/{id}");
  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b) => {
          b.addInstruction(file("prepare.md"));
          b.addInstruction(
            "The target branch is the one the task's text names, the remote's default branch when it names none; create the task branch from it on the remote."
          );
        })
        .addOutcome("DONE", "task branch and worktree are ready")
        .addOutcome("NO_TESTS", "task branch and worktree are ready, and the task's `Tests` says none")
    )
  );
  wf.addStep(
    "tests",
    new Step(
      testWriter
        .slot((b, task) => {
          b.addAttachment(task.lastAnswer("development"));
          b.addAttachment(task.lastAnswer("review-triage"));
        })
        .addOutcome("DONE", "tests written and committed, or existing coverage confirmed")
        .addOutcome("TASK_DOES_NOT_FIT", "the task contradicts the codebase or cannot be tested as written")
    )
  );
  wf.addStep("build", build);
  wf.addStep("release", release);
  wf.addStep(
    "stuck",
    new Gate((b, task) => {
      b.addInstruction(
        "The task cannot go on by itself: it does not fit the code, a finding needs a decision, or a limit ran out. Say which, and what every round tried."
      );
      b.addAttachment(task.answers("development"));
      b.addAttachment(task.answers("review-triage"));
      b.addAttachment(task.lastAnswer("ci"));
    })
      .addOutcome("RETRY", "back to development with the owner's decision")
      .addOutcome("RETEST", "back to the test writer with the owner's decision")
      .addOutcome("ACCEPT", "the code is accepted as it is; go on to CI")
      .addOutcome("ABANDONED", "drop the task; what it was for goes to a new breakdown when it is still needed")
  );
  const cleanup = (meaning) =>
    new Step(gitOps.slot((b) => b.addInstruction(file("cleanup.md"))).addOutcome("DONE", meaning));
  wf.addStep("cleanup", cleanup("worktree and landed branch cleaned up"));
  wf.addStep("cleanup-abandoned", cleanup("worktree cleaned up for the abandoned task"));

  wf.addExit("done");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "tests", "DONE");
  wf.addTransition("prepare", "build", "NO_TESTS");
  wf.addTransition("tests", "build", "DONE");
  wf.addTransition("tests", "stuck", "TASK_DOES_NOT_FIT");
  wf.addTransition("build", "release", "reviewed");
  wf.addTransition("build", "tests", "retest");
  wf.addTransition("build", "stuck", "stuck");
  wf.addTransition("release", "cleanup", "landed");
  wf.addTransition("release", "build", "rework");
  wf.addTransition("release", "stuck", "stuck");
  wf.addTransition("release", "cleanup-abandoned", "abandoned");
  wf.addTransition("stuck", "build", "RETRY");
  wf.addTransition("stuck", "tests", "RETEST");
  wf.addTransition("stuck", "release", "ACCEPT");
  wf.addTransition("stuck", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("cleanup", "done", "DONE");
  wf.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return wf;
};
