"use strict";

const { Workflow, Step, Gate, limit, file } = require("lgtm");
const { architect, rootCauseAnalyst, gitOps, testWriter, developer, reviewer, qa, ci } = require("./roles");

const sentByQa = (task) => task.history.filter((h) => h.step === "review" || h.step === "qa").at(-1)?.step === "qa";
const needsTests = (task) => task.history.filter((h) => h.step === "architecture").at(-1)?.outcome === "TESTS";

exports.description =
  "One ticket on autopilot: architecture and its review, tests, code, review, QA, CI and a merge into the default branch; the owner is asked only when it gets stuck";

exports.workflow = () => {
  const build = new Workflow("build");
  build.addStep(
    "development",
    new Step(
      developer
        .slot((b, task) => {
          b.addInstruction(file("tasks/development.md"));
          b.addAttachment(task.lastAnswer("prepare"));
          b.addAttachment(task.answers("development"));
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.lastAnswer("architecture-review"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("root-cause"));
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("DONE", "the task is implemented, and the checks pass, but for the failures that `prepare` recorded")
        .addOutcome("TESTS_DO_NOT_FIT", "a test contradicts the architecture or cannot pass without a special case")
        .addOutcome("ARCHITECTURE_DOES_NOT_FIT", "the task cannot be done without a change of the architecture")
    )
  );
  build.addStep(
    "review",
    new Step(
      reviewer
        .slot((b, task) => {
          b.addInstruction(file("tasks/review-task.md"));
          b.addInstruction(file("templates/findings.md"));
          b.addAttachment(task.lastAnswer("root-cause"));
        })
        .as("task")
        .addOutcome("PASS", "no findings")
        .addOutcome("NEEDS_FIX", "at least one finding, BLOCKING or MINOR"),
      reviewer
        .slot((b, task) => {
          b.addInstruction(file("tasks/review-tests.md"));
          b.addInstruction(file("templates/findings.md"));
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.lastAnswer("architecture-review"));
          b.addAttachment(task.lastAnswer("root-cause"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("qa"));
        })
        .as("tests")
        .addOutcome("PASS", "no findings")
        .addOutcome("NEEDS_FIX", "at least one finding, BLOCKING or MINOR"),
      reviewer
        .slot((b, task) => {
          b.addInstruction(file("tasks/review-architecture.md"));
          b.addInstruction(file("templates/findings.md"));
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.answers("root-cause"));
        })
        .as("architecture")
        .addOutcome("PASS", "no findings")
        .addOutcome("NEEDS_FIX", "at least one finding, BLOCKING or MINOR")
    )
  );
  build.addStep(
    "qa",
    new Step(
      qa
        .slot((b, task) => {
          b.addInstruction(file("tasks/qa.md"));
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.answers("qa"));
        })
        .addOutcome("PASS", "all QA scenarios passed with no findings")
        .addOutcome("NEEDS_FIX", "a scenario failed or QA recorded findings")
    )
  );
  build.addStep(
    "root-cause",
    new Step(
      rootCauseAnalyst
        .slot((b, task) => {
          b.addInstruction(file("tasks/root-cause.md"));
          b.addInstruction("Judge every finding of the step that sent the task here, the latest of `review` and `qa`, whatever its severity.");
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.answers("development"));
          b.addAttachment(task.answers("review"));
          b.addAttachment(task.lastAnswer("qa"));
          b.addAttachment(task.answers("root-cause"));
        })
        .addOutcome("PASS", "every finding is dropped")
        .addOutcome("FIX", "mistakes in a sound structure; fix them in code")
        .addOutcome("FIX_TESTS", "mistakes in a sound structure, some of them in tests; fix the tests first")
        .addOutcome("REARCHITECT", "the structure is the source; the architect divides it anew within what the owner set")
        .addOutcome("NEEDS_DECISION", "the source is outside what the agents may change, or a finding is not settled; the owner decides")
    )
  );
  build.addStep(
    "open-findings",
    new Step(
      rootCauseAnalyst
        .slot((b, task) => {
          b.addInstruction(file("tasks/open-findings.md"));
          b.addInstruction(file("templates/findings.md"));
          b.addAttachment(task.answers("root-cause"));
          b.addAttachment(task.answers("review"));
          b.addAttachment(task.answers("qa"));
        })
        .addOutcome("MINOR_ONLY", "every finding left is MINOR; the task goes on")
        .addOutcome("NEEDS_DECISION", "a BLOCKING finding is left; the owner decides")
    )
  );
  build.addExit("verified");
  build.addExit("retest");
  build.addExit("rearchitect");
  build.addExit("stuck");
  build.setStartStep("development");
  build.addTransition("development", "review", "DONE");
  build.addTransition("development", "retest", "TESTS_DO_NOT_FIT", limit(4));
  build.addTransition("development", "stuck", "TESTS_DO_NOT_FIT");
  build.addTransition("development", "rearchitect", "ARCHITECTURE_DOES_NOT_FIT", limit(4));
  build.addTransition("development", "stuck", "ARCHITECTURE_DOES_NOT_FIT");
  build.addTransition("review", "qa", (r) => r.all("PASS"), "PASS");
  build.addTransition("review", "root-cause", (r) => r.any("NEEDS_FIX"), "NEEDS_FIX");
  build.addTransition("qa", "verified", "PASS");
  build.addTransition("qa", "root-cause", "NEEDS_FIX");
  build.addTransition("root-cause", "verified", "PASS", sentByQa);
  build.addTransition("root-cause", "qa", "PASS", limit(4));
  build.addTransition("root-cause", "stuck", "PASS");
  build.addTransition("root-cause", "development", "FIX", limit(4));
  build.addTransition("root-cause", "open-findings", "FIX");
  build.addTransition("root-cause", "retest", "FIX_TESTS", limit(4));
  build.addTransition("root-cause", "open-findings", "FIX_TESTS");
  build.addTransition("root-cause", "rearchitect", "REARCHITECT", limit(4));
  build.addTransition("root-cause", "open-findings", "REARCHITECT");
  build.addTransition("root-cause", "stuck", "NEEDS_DECISION");
  build.addTransition("open-findings", "verified", "MINOR_ONLY", sentByQa);
  build.addTransition("open-findings", "qa", "MINOR_ONLY", limit(4));
  build.addTransition("open-findings", "stuck", "MINOR_ONLY");
  build.addTransition("open-findings", "stuck", "NEEDS_DECISION");

  const release = new Workflow("release");
  release.addStep(
    "ci",
    new Step(
      ci
        .slot((b, task) => {
          b.addInstruction(file("tasks/ci.md"));
          b.addInstruction(file("tasks/minor-scope.md"));
          b.addInstruction("The pull request goes into the target branch, `Base:` in the attached answer of `prepare`.");
          b.addAttachment(task.lastAnswer("prepare"));
        })
        .addOutcome("PASS", "every check of CI ran and passed, but for failures that were there before the branch, and the branch merges cleanly")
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
          b.addInstruction(file("tasks/minor-fix.md"));
          b.addInstruction(file("tasks/minor-scope.md"));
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
            "Merge the task's pull request into the target branch, `Base:` in the attached answer of `prepare`, by the repository's convention, then wait for the CI of the target branch. When it fails because of this merge, revert the merge there, so that the branch works again, and bring the target branch into the task branch so that the difference between them is the whole change of the task again: after a merge commit, that takes reverting the revert on the task branch. When the protection of the target branch asks for a person, merge nothing."
          );
          b.addAttachment(task.lastAnswer("ci"));
        })
        .addOutcome("MERGED", "the pull request is merged, and the checks of the target branch ran with no failure that the merge brought")
        .addOutcome("REVERTED", "a check of the target branch failed because of the merge, and the merge is reverted")
        .addOutcome("OWNER_MERGES", "the target branch takes merges from the owner only")
        .addOutcome("CONFLICT", "the target branch moved and the branch conflicts with it")
    )
  );
  release.addStep(
    "landing",
    new Gate((b, task) => {
      b.addInstruction(file("tasks/minor-scope.md"));
      b.addInstruction("The target branch takes merges from the owner only. Bring the pull request and what the checks left unfixed.");
      b.addAttachment(task.lastAnswer("ci"));
      b.addAttachment(task.answers("review"));
      b.addAttachment(task.lastAnswer("qa"));
      b.addAttachment(task.answers("root-cause"));
      b.addAttachment(task.lastAnswer("open-findings"));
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
  release.addTransition("ci", "minor-fix", "MINOR_FIX", limit(4));
  release.addTransition("ci", "stuck", "MINOR_FIX");
  release.addTransition("ci", "rework", "FAIL", limit(4));
  release.addTransition("ci", "stuck", "FAIL");
  release.addTransition("ci", "rework", "CONFLICT", limit(4));
  release.addTransition("ci", "stuck", "CONFLICT");
  release.addTransition("minor-fix", "ci", "DONE");
  release.addTransition("minor-fix", "rework", "NEEDS_FIX");
  release.addTransition("merge", "landed", "MERGED");
  release.addTransition("merge", "stuck", "REVERTED");
  release.addTransition("merge", "landing", "OWNER_MERGES");
  release.addTransition("merge", "ci", "CONFLICT", limit(4));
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
          b.addInstruction(file("tasks/prepare.md"));
          b.addInstruction(file("tasks/baseline.md"));
          b.addInstruction(
            "The target branch is the remote's default branch, unless the task's text names another or its parent item says that its tickets share a branch of their own. Create a missing parent branch from the remote's default branch, named by the repository's conventions, and push it; when a neighbouring task pushed it first, take theirs. Create the task branch from the target branch on the remote."
          );
        })
        .addOutcome("DONE", "task branch and worktree are ready")
    )
  );
  wf.addStep(
    "architecture",
    new Step(
      architect
        .slot((b, task) => {
          b.addInstruction(file("tasks/architecture.md"));
          b.addInstruction(
            "The decisions of the parent item and of the owner are what this task fits into: read them first and stay within them. Work that belongs to a neighbouring ticket stays there. The target branch works after this ticket alone: a behaviour that is not complete stays out of the users' reach, and a change that breaks callers puts the new form beside the old one until a later ticket removes it."
          );
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.answers("architecture-review"));
          b.addAttachment(task.lastAnswer("tests"));
          b.addAttachment(task.lastAnswer("development"));
          b.addAttachment(task.answers("root-cause"));
        })
        .addOutcome("TESTS", "the architecture is ready, and the change needs new or changed tests")
        .addOutcome("NO_TESTS", "the architecture is ready, and existing tests cover all the behaviour that changes")
        .addOutcome("NEEDS_DECISION", "the task does not fit the given architecture, contradicts the code, is several tasks, or drops data or weakens a protection without an agreement; the owner decides")
    )
  );
  wf.addStep(
    "architecture-review",
    new Step(
      architect
        .slot((b, task) => {
          b.addInstruction(file("tasks/architecture-review.md"));
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.answers("architecture-review"));
        })
        .addOutcome("PASS", "the architecture holds, and `Behaviour` is empty")
        .addOutcome("PASS_WITH_BEHAVIOUR", "the architecture holds, and `Behaviour` names something for the tests")
        .addOutcome("NEEDS_FIX", "at least one finding that only a change of the architecture or the owner's decision removes")
    )
  );
  wf.addStep(
    "tests",
    new Step(
      testWriter
        .slot((b, task) => {
          b.addInstruction(file("tasks/tests.md"));
          b.addAttachment(task.lastAnswer("prepare"));
          b.addAttachment(task.lastAnswer("architecture"));
          b.addAttachment(task.lastAnswer("architecture-review"));
          b.addAttachment(task.lastAnswer("development"));
          b.addAttachment(task.lastAnswer("root-cause"));
        })
        .addOutcome("DONE", "tests written and committed, or existing coverage confirmed")
        .addOutcome("ARCHITECTURE_DOES_NOT_FIT", "the behaviour cannot be tested without a change of the architecture")
    )
  );
  wf.addStep("build", build);
  wf.addStep("release", release);
  wf.addStep(
    "stuck",
    new Gate((b, task) => {
      b.addInstruction(
        "The task cannot go on by itself: it does not fit the given architecture or the code, drops data or weakens a protection without an agreement, a finding needs a decision, or a limit ran out. Say which, what every round tried, and where the findings come from by the latest root cause. When the architect asked, no architecture is in force yet, and the way on is REARCHITECT."
      );
      b.addAttachment(task.lastAnswer("architecture"));
      b.addAttachment(task.answers("architecture-review"));
      b.addAttachment(task.answers("development"));
      b.addAttachment(task.answers("root-cause"));
      b.addAttachment(task.lastAnswer("open-findings"));
      b.addAttachment(task.lastAnswer("ci"));
      b.addAttachment(task.lastAnswer("merge"));
    })
      .addOutcome("RETRY", "back to development with the owner's decision")
      .addOutcome("RETEST", "back to the test writer with the owner's decision")
      .addOutcome("REARCHITECT", "back to the architect with the owner's decision")
      .addOutcome("ACCEPT", "the code is accepted as it is; go on to CI")
      .addOutcome("ABANDONED", "drop the task")
  );
  const cleanup = (meaning) =>
    new Step(gitOps.slot((b) => b.addInstruction(file("tasks/cleanup.md"))).addOutcome("DONE", meaning));
  wf.addStep("cleanup", cleanup("worktree and landed branch cleaned up"));
  wf.addStep("cleanup-abandoned", cleanup("worktree cleaned up for the abandoned task"));

  wf.addExit("done");
  wf.addExit("abandoned");
  wf.setStartStep("prepare");

  wf.addTransition("prepare", "architecture", "DONE");
  wf.addTransition("architecture", "architecture-review", "TESTS");
  wf.addTransition("architecture", "architecture-review", "NO_TESTS");
  wf.addTransition("architecture", "stuck", "NEEDS_DECISION");
  wf.addTransition("architecture-review", "tests", "PASS", needsTests);
  wf.addTransition("architecture-review", "tests", "PASS_WITH_BEHAVIOUR");
  wf.addTransition("architecture-review", "build", "PASS", "PASS (no new tests)");
  wf.addTransition("architecture-review", "architecture", "NEEDS_FIX", limit(4));
  wf.addTransition("architecture-review", "stuck", "NEEDS_FIX");
  wf.addTransition("tests", "build", "DONE");
  wf.addTransition("tests", "architecture", "ARCHITECTURE_DOES_NOT_FIT", limit(4));
  wf.addTransition("tests", "stuck", "ARCHITECTURE_DOES_NOT_FIT");
  wf.addTransition("build", "release", "verified");
  wf.addTransition("build", "tests", "retest");
  wf.addTransition("build", "architecture", "rearchitect");
  wf.addTransition("build", "stuck", "stuck");
  wf.addTransition("release", "cleanup", "landed");
  wf.addTransition("release", "build", "rework");
  wf.addTransition("release", "stuck", "stuck");
  wf.addTransition("release", "cleanup-abandoned", "abandoned");
  wf.addTransition("stuck", "build", "RETRY");
  wf.addTransition("stuck", "tests", "RETEST");
  wf.addTransition("stuck", "architecture", "REARCHITECT");
  wf.addTransition("stuck", "release", "ACCEPT");
  wf.addTransition("stuck", "cleanup-abandoned", "ABANDONED");
  wf.addTransition("cleanup", "done", "DONE");
  wf.addTransition("cleanup-abandoned", "abandoned", "DONE");

  return wf;
};
