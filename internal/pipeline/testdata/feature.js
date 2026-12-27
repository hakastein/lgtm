const { Workflow, Step, Gate, Role, REROUTED, limit } = require("lgtm");
const dev = new Role("dev", (b) => b.resume(dev));
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const reviewer = new Role("reviewer");

exports.description = "Build, review, approve";
exports.workflow = () => {
  const work = new Workflow("work");
  work.addStep("build", new Step(
    dev.slot((b, task) => {
      const last = task.history[task.history.length - 1];
      b.addInstruction(`round ${task.round} of ${task.id}: ${task.reason}, ${task.answers("build").length} answers, after ${last ? last.outcome : "nothing"}`);
    })
      .addHelper(writer, "polish")
      .addOutcome("DONE", "built")
      .addOutcome(REROUTED, "needs another workflow")
  ));
  work.addExit("built");
  work.addExit(REROUTED);
  work.setStartStep("build");
  work.addTransition("build", "built", "DONE");
  work.addTransition("build", REROUTED, REROUTED);

  const wf = new Workflow("feature");
  wf.addStep("work", work);
  wf.addStep("review", new Step(
    reviewer.slot((b) => {
      b.addCommand("git", ["--version"]);
      b.addCommand("git", ["no-such-subcommand"]);
    })
      .addHelper(writer, (b) => {
        b.addCommand("git", ["--version"]);
        b.addCommand("git", ["--exec-path"]);
      })
      .addOutcome("CLEAN", "nothing found")
      .addOutcome("FOUND", "fix it")
  ));
  wf.addStep("approve", new Gate("ship it?").addOutcome("PASS", "ship").addOutcome("BACK", "build again"));
  wf.addExit("done");
  wf.addExit(REROUTED);
  wf.setStartStep("work");
  wf.addTransition("work", "review", "built");
  wf.addTransition("work", REROUTED, REROUTED);
  wf.addTransition("review", "work", "FOUND", limit(1));
  wf.addTransition("review", "approve", "FOUND");
  wf.addTransition("review", "approve", "CLEAN");
  wf.addTransition("approve", "done", "PASS");
  wf.addTransition("approve", "work", "BACK");
  return wf;
};
