const { Workflow, Step, Gate, Role, file } = require("lgtm");
const dev = new Role("dev");
const helper = new Role("helper");
const nobody = new Role("nobody");
exports.description = "Every step lacks something";
exports.workflow = () => {
  const wf = new Workflow("lacking");
  wf.addStep("work", new Step(
    dev.slot((b) => {
      b.setSoul("no-soul.md");
      b.addInstruction(file("no-file.md"));
      b.addSkill("no-skill");
    })
      .addHelper(helper, (b) => b.addCommand("refused-in-helper"))
      .addOutcome("AGAIN", "once more")
      .addOutcome("DONE", "done")
  ));
  wf.addStep("approve", new Gate((b) => b.addCommand("refused-at-gate")).addOutcome("PASS", "go on"));
  wf.addStep("modelless", new Step(nobody.slot("go").addOutcome("DONE", "done")));
  wf.addStep("dynamic", new Step(nobody.slot((b, task) => b.addInstruction(task.history[0].reports[0].answer)).addOutcome("DONE", "done")));
  wf.addStep("collide", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "work", "AGAIN");
  wf.addTransition("work", "approve", "DONE");
  wf.addTransition("approve", "modelless", "PASS");
  wf.addTransition("modelless", "dynamic", "DONE");
  wf.addTransition("dynamic", "collide", "DONE");
  wf.addTransition("collide", "done", "DONE");
  return wf;
};
