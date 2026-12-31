"use strict";

const { Role, file } = require("lgtm");

const parentBranchRule =
  "The parent item of a ticket is its epic. An epic has a branch of its own only when its text says so; that branch is named `epic-<number of the epic>-<short name>`. Fetch the remote before you look for it; when several match, report CANNOT with their names.";

const writer = new Role("writer", (b) => {
  b.addInstruction(file("roles/writer.md"));
  b.addSkill("domain-naming");
  b.addSkill("writing-for-agents");
  b.addSkill("writing-code-comments");
});

const architect = new Role("architect", (b) => {
  b.addInstruction(file("roles/architect.md"));
  b.addSkill("software-design");
  b.addSkill("test-design");
  b.addSkill("domain-naming");
  b.addSkill("codebase-design");
  b.addSkill("owner-engineering-defaults");
});

const rootCauseAnalyst = new Role("root-cause-analyst", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
  b.addInstruction("LLaMer's `major` and `critical` are `BLOCKING`, its `minor` is `MINOR`.");
  b.addSkill("software-design");
  b.addSkill("test-design");
  b.addSkill("codebase-design");
  b.addSkill("owner-engineering-defaults");
});

const testWriter = new Role("test-writer", (b) => {
  b.addInstruction(file("roles/test-writer.md"));
  b.addSkill("test-design");
  b.addSkill("domain-naming");
  b.addSkill("useful-tests");
  b.addSkill("writing-go-tests");
});

const developer = new Role("developer", (b) => {
  b.addInstruction(file("roles/developer.md"));
  b.addSkill("software-design");
  b.addSkill("domain-naming");
  b.addSkill("owner-engineering-defaults");
  b.addSkill("useful-tests");
  b.addSkill("writing-go-tests");
  b.addSkill("writing-code-comments");
  b.addHelper(writer);
});

const reviewer = new Role("reviewer", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
  b.addAttachment(task.answers("review"));
  b.addInstruction(file("roles/reviewer.md"));
  b.addSkill("software-design");
  b.addSkill("test-design");
  b.addSkill("domain-naming");
});

const llamer = new Role("llamer", (b, task) => {
  b.addInstruction(
    `Run LLaMer once, in Worktree, and report its result; judging and fixing the findings is the work of other steps. Fetch the remote first. Command: llamer --config "${task.repo}/.llamer.json" --head HEAD <range> --task "${task.taskFile}"`
  );
  b.addInstruction(
    "The range is what no round has read yet. With no earlier LLaMer answer in Attachments it is `--exclude \"origin/<target branch>\"`, the target branch being `Base:` in the answer of `prepare`. With one it is `--base <head of the latest LLaMer answer>`, or the first form when the target branch was merged into the task branch after that head."
  );
  b.addInstruction(
    "LLaMer sees only the range. With an earlier `root-cause` answer in Attachments, read the code at HEAD yourself at the place of each finding that answer sent to a fix. Append one that is still there to your answer after the output, as a YAML comment line `# still open: <finding>`."
  );
  b.addInstruction(
    "Send stdout and stderr to two files in a new temporary directory. A run takes about 10 minutes: keep the one process running and wait for it with the longest wait your tool allows; its log grows in the stderr file."
  );
  b.addInstruction(
    "Your answer is the stdout file, otherwise unedited: pass it to the report as --file and the stderr file as --attach."
  );
  b.addInstruction(
    "The outcome is the first that holds:\n1. NEEDS_FIX: `findings` holds one of severity `major` or `critical`, or a finding is still open.\n2. CANNOT: `ok` is false or `gaps` is not empty; the failure or the gaps are the reason.\n3. NEEDS_FIX: `findings` holds a `minor` one.\n4. PASS: none of these."
  );
  b.addLaunchInstruction(
    "Start this agent outside a sandbox (full access, network): llamer starts codex processes with a sandbox of their own, writes .llamer/ in the worktree, and `lgtm task report` writes the LGTM database."
  );
});

const qa = new Role("qa", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
  b.addInstruction(file("roles/qa.md"));
});

const gitOps = new Role("git-ops", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
});

const ci = new Role("ci", (b) => {
  b.addSkill("delivering-merge-requests");
  b.addSkill("writing-mr-descriptions");
});

module.exports = {
  parentBranchRule,
  writer,
  architect,
  rootCauseAnalyst,
  testWriter,
  developer,
  reviewer,
  llamer,
  qa,
  gitOps,
  ci,
};
