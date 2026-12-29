"use strict";

const { Role, file } = require("lgtm");

const writer = new Role("writer", (b) => {
  b.addInstruction(file("writer.md"));
  b.addSkill("domain-naming");
});

const architect = new Role("architect", (b) => {
  b.addInstruction(file("architect.md"));
  b.addSkill("module-design");
  b.addSkill("test-design");
  b.addSkill("domain-naming");
});

const lead = new Role("lead", (b) => {
  b.addInstruction(file("lead.md"));
  b.addSkill("module-design");
  b.addSkill("domain-naming");
});

const security = new Role("security", (b) => {
  b.addInstruction(file("security.md"));
});

const gitOps = new Role("git-ops", (b) => {
  b.addInstruction("Perform the repository git and worktree operation described below.");
});

const rootCauseAnalyst = new Role("root-cause-analyst", (b) => {
  b.addInstruction(file("root-cause.md"));
  b.addSkill("module-design");
  b.addSkill("test-design");
});

const testWriter = new Role("test-writer", (b) => {
  b.addInstruction(file("test-writer.md"));
  b.addSkill("test-design");
  b.addSkill("domain-naming");
});

const developer = new Role("developer", (b) => {
  b.addInstruction(file("developer.md"));
  b.addSkill("module-design");
  b.addSkill("domain-naming");
  b.addHelper(writer);
});

const reviewer = new Role("reviewer", (b) => {
  b.addInstruction(file("reviewer.md"));
  b.addSkill("module-design");
  b.addSkill("test-design");
  b.addSkill("domain-naming");
});

const qa = new Role("qa", (b) => {
  b.addInstruction(file("qa.md"));
});

const ci = new Role("ci", (b) => {
  b.addInstruction(file("ci.md"));
});

module.exports = {
  architect,
  rootCauseAnalyst,
  lead,
  security,
  gitOps,
  testWriter,
  developer,
  writer,
  reviewer,
  qa,
  ci,
};
