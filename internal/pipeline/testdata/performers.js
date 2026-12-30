const { Workflow, Step, Gate, Role } = require("lgtm");
const developer = new Role("developer");
const reviewer = new Role("reviewer");
const writer = new Role("writer");
exports.description = "Two slots of one role, a helper, a dynamic brief and a gate";
exports.workflow = () => {
  const wf = new Workflow("performers");
  wf.addStep("build", new Step(
    developer.slot((b, task) => b.addInstruction(task.history[0].reports[0].answer)).addOutcome("DONE", "built")
  ));
  wf.addStep("review", new Step(
    reviewer.slot("the standards").as("standards").addHelper(writer, "polish").addOutcome("DONE", "reviewed"),
    reviewer.slot("the spec").as("spec").addOutcome("DONE", "reviewed")
  ));
  wf.addStep("approve", new Gate("ship it?").addOutcome("PASS", "ship"));
  wf.addExit("done");
  wf.setStartStep("build");
  wf.addTransition("build", "review", "DONE");
  wf.addTransition("review", "approve", (r) => r.all("DONE"));
  wf.addTransition("approve", "done", "PASS");
  return wf;
};
