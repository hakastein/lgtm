const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Fast hotfix workflow";
exports.workflow = () => {
  const sm = new Workflow("hotfix");
  sm.addStep("fix", new Step(dev.slot("fix").addOutcome("DONE", "fixed")));
  sm.addExit("done");
  sm.setStartStep("fix");
  sm.addTransition("fix", "done", "DONE");
  return sm;
};
