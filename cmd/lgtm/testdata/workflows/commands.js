const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
const verifier = new Role("verifier", (b) => b.addCommand(PROGRAM, ARGS));
exports.description = "A command at an agent step and at a gate";
exports.workflow = () => {
  const wf = new Workflow("commands");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addStep("verify", new Step(verifier.slot("judge the output").addOutcome("PASS", "good")));
  wf.addStep("approve", new Gate((b) => b.addCommand(PROGRAM, ARGS)).addOutcome("PASS", "ship"));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "verify", "DONE");
  wf.addTransition("verify", "approve", "PASS");
  wf.addTransition("approve", "done", "PASS");
  return wf;
};
