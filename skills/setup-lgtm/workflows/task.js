"use strict";

const { Workflow, Step, Gate, limit, file } = require("lgtm");
const { architect, rootCauseAnalyst, gitOps, testWriter, developer, reviewer, qa, ci } = require("./roles");

exports.description =
  "One ticket on autopilot: design, tests, code, review, CI, merge into the branch of its parent item; the owner is asked only when it gets stuck, or when it goes into the default branch";

exports.workflow = () => {
  const build = new Workflow("build");
  build.addStep(
    "development",
    new Step(
      developer
        .slot((b, task) => {
          b.resume(developer);
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("review-triage"));
          b.addAttachment(task.lastAnswer("root-cause"));
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("DONE", "the task is implemented and the checks pass")
        .addOutcome("TESTS_DO_NOT_FIT", "a test contradicts the design or cannot pass without a special case")
        .addOutcome("DESIGN_DOES_NOT_FIT", "the design contradicts the codebase or leaves a choice open")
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
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.answers("review"));
          b.addAttachment(task.answers("review-triage"));
        })
        .addOutcome("PASS", "every finding is dropped")
        .addOutcome("FIX", "findings to fix in production code")
        .addOutcome("FIX_TESTS", "findings to fix in tests first")
        .addOutcome("NEEDS_DECISION", "a finding the task does not settle; the owner decides")
    )
  );
  build.addStep(
    "root-cause",
    new Step(
      rootCauseAnalyst
        .slot((b, task) => {
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.answers("development"));
          b.addAttachment(task.answers("review"));
          b.addAttachment(task.answers("review-triage"));
        })
        .addOutcome("LOCAL", "separate mistakes in a sound structure; fix them in code")
        .addOutcome("LOCAL_TESTS", "separate mistakes in a sound structure, some of them in tests; fix the tests first")
        .addOutcome("STRUCTURE", "the design is the source; the architect designs again within the given architecture")
        .addOutcome("ARCHITECTURE", "only a departure from the given architecture removes the source; the owner decides")
    )
  );
  build.addExit("reviewed");
  build.addExit("retest");
  build.addExit("redesign");
  build.addExit("stuck");
  build.setStartStep("development");
  build.addTransition("development", "review", "DONE");
  build.addTransition("development", "retest", "TESTS_DO_NOT_FIT", limit(1));
  build.addTransition("development", "stuck", "TESTS_DO_NOT_FIT");
  build.addTransition("development", "redesign", "DESIGN_DOES_NOT_FIT", limit(1));
  build.addTransition("development", "stuck", "DESIGN_DOES_NOT_FIT");
  build.addTransition("review", "reviewed", (r) => r.all("PASS"), "PASS");
  build.addTransition("review", "review-triage", (r) => r.any("NEEDS_FIX"), "NEEDS_FIX");
  build.addTransition("review-triage", "reviewed", "PASS");
  build.addTransition("review-triage", "development", "FIX", limit(1));
  build.addTransition("review-triage", "root-cause", "FIX");
  build.addTransition("review-triage", "retest", "FIX_TESTS", limit(1));
  build.addTransition("review-triage", "root-cause", "FIX_TESTS");
  build.addTransition("review-triage", "stuck", "NEEDS_DECISION");
  build.addTransition("root-cause", "development", "LOCAL", limit(1));
  build.addTransition("root-cause", "stuck", "LOCAL");
  build.addTransition("root-cause", "retest", "LOCAL_TESTS", limit(1));
  build.addTransition("root-cause", "stuck", "LOCAL_TESTS");
  build.addTransition("root-cause", "redesign", "STRUCTURE", limit(1));
  build.addTransition("root-cause", "stuck", "STRUCTURE");
  build.addTransition("root-cause", "stuck", "ARCHITECTURE");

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
        .addOutcome("PASS", "CI checks passed and the branch merges cleanly into the branch of the parent item")
        .addOutcome("PASS_DEFAULT", "CI checks passed and the branch merges cleanly into the default branch, where nothing checks it again")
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
            "Merge the task's pull request into the target branch, `Base:` in the attached answer of `prepare`, by the repository's convention. When its protection asks for a person, or it is the remote's default branch, merge nothing and leave it to the owner."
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
    "qa",
    new Step(
      qa
        .slot((b, task) => b.addAttachment(task.lastAnswer("design")))
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("NEEDS_FIX", "a scenario failed or QA recorded findings; the owner sees them with the pull request")
    )
  );
  release.addStep(
    "landing",
    new Gate((b, task) => {
      b.addInstruction(file("minor-fix.md"));
      b.addInstruction("The owner reviews the pull request and decides whether to land it. Bring what QA found first.");
      b.addAttachment(task.lastAnswer("ci"));
      b.addAttachment(task.answers("review"));
      b.addAttachment(task.lastAnswer("qa"));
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
  release.addTransition("ci", "qa", "PASS_DEFAULT");
  release.addTransition("qa", "landing", "PASS");
  release.addTransition("qa", "landing", "NEEDS_FIX");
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
            "The target branch is the one the task's text names; otherwise the branch of its parent item, when it has one; otherwise the remote's default branch. Create a missing parent branch from the remote's default branch, named by the repository's conventions, and push it; when a neighbouring task pushed it first, take theirs. Create the task branch from the target branch on the remote."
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
          b.addInstruction(
            "The decisions of the parent item and of the owner are the architecture this task fits into. Read them first and design within them. Work that belongs to a neighbouring ticket stays there."
          );
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("development"));
          b.addAttachment(task.answers("root-cause"));
        })
        .addOutcome("TESTS", "the design is ready and names behaviour that needs new or changed tests")
        .addOutcome("NO_TESTS", "the design is ready and changes no behaviour that existing tests leave uncovered")
        .addOutcome("NEEDS_DECISION", "the task does not fit the given architecture, contradicts the code or is several tasks; the owner decides")
    )
  );
  wf.addStep(
    "tests",
    new Step(
      testWriter
        .slot((b, task) => {
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.lastAnswer("development"));
          b.addAttachment(task.lastAnswer("review-triage"));
          b.addAttachment(task.lastAnswer("root-cause"));
        })
        .addOutcome("DONE", "tests written and committed, or existing coverage confirmed")
        .addOutcome("DESIGN_DOES_NOT_FIT", "the design contradicts the codebase or cannot be tested as written")
    )
  );
  wf.addStep("build", build);
  wf.addStep("release", release);
  wf.addStep(
    "stuck",
    new Gate((b, task) => {
      b.addInstruction(
        "The task cannot go on by itself: it does not fit the given architecture or the code, a finding needs a decision, or a limit ran out. Say which, what every round tried, and where the findings come from by the latest root cause."
      );
      b.addAttachment(task.lastAnswer("design"));
      b.addAttachment(task.answers("development"));
      b.addAttachment(task.answers("review-triage"));
      b.addAttachment(task.answers("root-cause"));
      b.addAttachment(task.lastAnswer("ci"));
    })
      .addOutcome("RETRY", "back to development with the owner's decision")
      .addOutcome("RETEST", "back to the test writer with the owner's decision")
      .addOutcome("REDESIGN", "back to the architect with the owner's decision")
      .addOutcome("ACCEPT", "the code is accepted as it is; go on to CI")
      .addOutcome("ABANDONED", "drop the task")
  );
  const cleanup = (meaning) =>
    new Step(gitOps.slot((b) => b.addInstruction(file("cleanup.md"))).addOutcome("DONE", meaning));
  wf.addStep("cleanup", cleanup("worktree and landed branch cleaned up"));
  wf.addStep("cleanup-abandoned", cleanup("worktree cleaned up for the abandoned task"));

  wf.addExit("done");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "design", "DONE");
  wf.addTransition("design", "tests", "TESTS");
  wf.addTransition("design", "build", "NO_TESTS");
  wf.addTransition("design", "stuck", "NEEDS_DECISION");
  wf.addTransition("tests", "build", "DONE");
  wf.addTransition("tests", "design", "DESIGN_DOES_NOT_FIT", limit(1));
  wf.addTransition("tests", "stuck", "DESIGN_DOES_NOT_FIT");
  wf.addTransition("build", "release", "reviewed");
  wf.addTransition("build", "tests", "retest");
  wf.addTransition("build", "design", "redesign");
  wf.addTransition("build", "stuck", "stuck");
  wf.addTransition("release", "cleanup", "landed");
  wf.addTransition("release", "build", "rework");
  wf.addTransition("release", "stuck", "stuck");
  wf.addTransition("release", "cleanup-abandoned", "abandoned");
  wf.addTransition("stuck", "build", "RETRY");
  wf.addTransition("stuck", "tests", "RETEST");
  wf.addTransition("stuck", "design", "REDESIGN");
  wf.addTransition("stuck", "release", "ACCEPT");
  wf.addTransition("stuck", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("cleanup", "done", "DONE");
  wf.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return wf;
};
