"use strict";

const { Workflow, Step, Gate, file } = require("lgtm");
const { architect, lead, security, gitOps } = require("./roles");

exports.description =
  "Design a change and break it down into bite-sized tasks; the owner approves it and picks the workflow its tasks run on, then the whole lands on `land`. Every change starts here, unless its text already is a bite-sized task";

exports.workflow = () => {
  const wf = new Workflow("breakdown");

  wf.addStep(
    "design",
    new Step(
      architect
        .slot((b, task) => {
          b.resume(architect);
          b.addInstruction(file("breakdown.md"));
          b.addAttachment(task.lastAnswer("design"));
          b.addAttachment(task.answers("design-review"));
        })
        .addOutcome("DONE", "the design is ready and every task of its breakdown is bite-sized")
    )
  );
  wf.addStep(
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
  wf.addStep(
    "approval",
    new Gate((b, task) => {
      b.addInstruction(
        "Bring the design, the list of its tasks and what the design review says about them. Ask which workflow builds the tasks, one for all or named per task, with your recommendation: `task` merges each without the owner, `supervised-task` brings every pull request to the owner."
      );
      b.addAttachment(task.lastAnswer("design"));
      b.addAttachment(task.answers("design-review"));
    })
      .addOutcome("APPROVED", "the tasks are built as designed, on the workflow the owner picked")
      .addOutcome("CHANGES_REQUESTED", "the architect changes the design or the breakdown")
      .addOutcome("REJECTED", "the change is not built")
  );
  wf.addStep(
    "prepare",
    new Step(
      gitOps
        .slot((b, task) => {
          b.addInstruction(
            "Read the `Tasks` section of the attached design. With two tasks or more, create the integration branch they merge into from the remote's default branch, named by the repository's conventions, and push it. With one task, create nothing: it merges into the default branch. Answer with one line, `Target branch: <name without the remote>`."
          );
          b.addAttachment(task.lastAnswer("design"));
        })
        .addOutcome("DONE", "the target branch of the tasks exists on the remote")
    )
  );

  wf.addExit("approved");
  wf.addExit("rejected");
  wf.setStartStep("design");

  wf.addTransition("design", "design-review", "DONE");
  wf.addTransition("design-review", "approval", "DONE");
  wf.addTransition("approval", "prepare", "APPROVED");
  wf.addTransition("approval", "design", "CHANGES_REQUESTED");
  wf.addTransition("approval", "rejected", "REJECTED");
  wf.addTransition("prepare", "approved", "DONE");

  return wf;
};
