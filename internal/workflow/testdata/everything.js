const { Workflow, Step, Gate, Role, limit, file, REROUTED } = require("lgtm");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const dev = new Role("dev", (b, task) => {
  b.addInstruction("dev instruction");
  b.addInstruction(file("role.md"));
  b.addSkill("lgtm");
  b.addAttachment(["a.txt", null, undefined]);
  b.addAttachment(null);
  b.setSoul("soul.md");
  b.addCommand("make", ["-out", "x"]);
  b.addCommand("make");
  b.addLaunchInstruction("note for the orchestrator");
  b.addHelper(writer, "polish");
  b.addHelper(writer);
  b.resume(dev);
  b.setInteractive();
});
const reviewer = new Role("reviewer");
const scoped = new Role("scoped", (b) => b.resume("scoped", { inWorkflow: true }));
const cleared = new Role("cleared", (b) => { b.addInstruction("dropped"); b.addHelper(writer); });
exports.description = "Every SDK v2 name";
exports.workflow = () => {
  const inner = new Workflow("inner");
  inner.addStep("again", new Step(
    reviewer.slot("first seat").as("rev-a").addOutcome("PASS", "ok").addOutcome("FAIL", "no"),
    reviewer.slot("second seat").as("rev-b").addOutcome("PASS", "ok").addOutcome("FAIL", "no")
  ));
  inner.addExit("ok");
  inner.addExit("failed");
  inner.setStartStep("again");
  inner.addTransition("again", "again", (r) => r.any("FAIL"), limit(2));
  inner.addTransition("again", "ok", (r) => r.all("PASS"));
  inner.addTransition("again", "failed", (r) => r.any("FAIL"));

  const wf = new Workflow("everything");
  wf.addStep("work", new Step(
    dev.slot((b, task) => b.addInstruction("work on " + task.id))
      .addHelper(writer, (b) => b.addInstruction("slot helper"))
      .addOutcome("DONE", "done")
      .addOutcome(REROUTED, "other workflow")
  ));
  wf.addStep("scoped", new Step(scoped.slot().addOutcome("DONE", "done")));
  wf.addStep("cleared", new Step(
    cleared.slot((b) => { b.clear(); b.addInstruction("fresh"); }).addOutcome("DONE", "done"),
    writer.slot((b) => { b.clearHelpers(); }).addOutcome("DONE", "done")
  ));
  wf.addStep("inner", inner);
  wf.addStep("gate", new Gate((b, task) => {
    b.addInstruction("decide");
    b.addInstruction(file("role.md"));
    b.addAttachment("a.txt");
    b.addCommand("make", ["-out", "gate"]);
  }).addOutcome("PASS", "ship").addOutcome("RETRY", "again"));
  wf.addExit("done");
  wf.addExit(REROUTED);
  wf.setStartStep("work");
  wf.addTransition("work", "scoped", "DONE");
  wf.addTransition("work", REROUTED, REROUTED);
  wf.addTransition("scoped", "cleared", "DONE");
  wf.addTransition("cleared", "inner", (r) => r.all("DONE"));
  wf.addTransition("inner", "gate", "ok");
  wf.addTransition("inner", "gate", "failed");
  wf.addTransition("gate", "done", "PASS");
  wf.addTransition("gate", "work", "RETRY");
  return wf;
};
