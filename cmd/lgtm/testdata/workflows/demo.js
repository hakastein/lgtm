const { Workflow, Step, Gate, Role, REROUTED, limit } = require("lgtm");
const dev = new Role("dev", (b) => b.addInstruction("dev role instruction"));
exports.description = "Demo agent and owner workflow";
exports.workflow = () => {
  const sm = new Workflow("demo");
  sm.addStep("work", new Step(
    dev.slot((b, task) => b.addInstruction("work on " + task.id + " (" + task.reason + ")"))
      .addOutcome("DONE", "work complete")
      .addOutcome("AGAIN", "one more round")
      .addOutcome(REROUTED, "needs another workflow")
  ));
  sm.addStep("gate", new Gate("approve work")
    .addOutcome("PASS", "ship it")
    .addOutcome("RETRY", "do it again")
  );
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("work");
  sm.addTransition("work", "gate", "DONE");
  sm.addTransition("work", "work", "AGAIN", limit(1));
  sm.addTransition("work", "gate", "AGAIN");
  sm.addTransition("work", REROUTED, REROUTED);
  sm.addTransition("gate", "done", "PASS");
  sm.addTransition("gate", "work", "RETRY");
  return sm;
};
