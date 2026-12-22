"use strict";

const { Role, file } = require("lgtm");

const epicBranchRule =
  "The branch of an epic is the one on the remote named `epic-<number of the epic>-<short name>`; every task of the epic shares it. Fetch the remote before you look for it; when several match, report CANNOT with their names.";

const addTargetBranch = (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
  b.addInstruction("The target branch is the one `Base:` names in the attached answer of `prepare`.");
};

const writer = new Role("writer", (b) => {
  b.addInstruction(file("writer.md"));
  b.addSkill("domain-naming");
  b.addSkill("writing-for-agents");
  b.addSkill("writing-code-comments");
});

const architect = new Role("architect", (b) => {
  b.addInstruction(file("architect.md"));
  b.addSkill("domain-naming");
  b.addSkill("codebase-design");
  b.addSkill("owner-engineering-defaults");
});

const testWriter = new Role("test-writer", (b) => {
  b.addInstruction(file("test-writer.md"));
  b.addSkill("domain-naming");
  b.addSkill("useful-tests");
  b.addSkill("writing-go-tests");
});

const developer = new Role("developer", (b) => {
  b.addInstruction(file("developer.md"));
  b.addSkill("domain-naming");
  b.addSkill("owner-engineering-defaults");
  b.addSkill("useful-tests");
  b.addSkill("writing-go-tests");
  b.addHelper(writer);
});

const llamer = new Role("llamer", (b, task) => {
  b.addInstruction(
    `Run LLaMer once, in Worktree, and report its result; judging and fixing the findings is the work of other steps. Command: llamer --config "${task.repo}/.llamer.json" --head HEAD --exclude "origin/<target branch>" --task "${task.taskFile}"`
  );
  b.addInstruction(
    "Send stdout and stderr to two files in a new temporary directory. A run takes about 10 minutes: keep the one process running and wait for it with the longest wait your tool allows; its log grows in the stderr file."
  );
  b.addInstruction(
    "Your answer is the stdout file, unedited: pass it to the report as --file and the stderr file as --attach. Pick the outcome by the result's `findings`: any finding is NEEDS_FIX, an empty list is PASS. When `ok` is false, or `gaps` is not empty and there are no findings, report CANNOT with the failure or the gaps as the reason."
  );
  b.addLaunchInstruction(
    "Start this agent outside a sandbox (full access, network): llamer starts codex processes with a sandbox of their own, writes .llamer/ in the worktree, and `lgtm task report` writes the LGTM database."
  );
});

const qa = new Role("qa", (b) => b.addInstruction(file("qa.md")));

const gitOps = new Role("git-ops", (b) => {
  b.addInstruction("Perform the repository git and worktree operation described below.");
});

const ci = new Role("ci", (b) => {
  b.addInstruction(file("ci.md"));
  b.addSkill("delivering-merge-requests");
  b.addSkill("writing-mr-descriptions");
});

module.exports = { epicBranchRule, addTargetBranch, writer, architect, testWriter, developer, llamer, qa, gitOps, ci };
