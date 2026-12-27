const { Workflow, Step, Role } = require("lgtm");

const dev = new Role("dev", (b) => b.addCommand(PROGRAM, ARGS));

exports.description = "One step that runs a program when the task starts";
exports.workflow = () => {
  const wf = new Workflow("blockers");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "finished")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
