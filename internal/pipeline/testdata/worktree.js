const { Workflow, Gate } = require("lgtm");
exports.description = "A gate with a program of the worktree";
exports.workflow = () => {
  const wf = new Workflow("worktree");
  wf.setWorktree(() => "tree");
  wf.addStep("approve", new Gate((b) => { b.addCommand("git", ["--version"]); b.addCommand("./check"); }).addOutcome("PASS", "ship"));
  wf.addExit("done");
  wf.setStartStep("approve");
  wf.addTransition("approve", "done", "PASS");
  return wf;
};
