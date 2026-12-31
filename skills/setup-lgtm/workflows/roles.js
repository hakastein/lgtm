"use strict";

const { Role, file } = require("lgtm");

const writer = new Role("writer", (b) => {
  b.addInstruction(file("roles/writer.md"));
  b.addSkill("domain-naming");
});

const architect = new Role("architect", (b) => {
  b.addInstruction(file("roles/architect.md"));
  b.addSkill("software-design");
  b.addSkill("test-design");
  b.addSkill("domain-naming");
});

const security = new Role("security", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
});

const gitOps = new Role("git-ops", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
});

const rootCauseAnalyst = new Role("root-cause-analyst", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
  b.addSkill("software-design");
  b.addSkill("test-design");
});

const testWriter = new Role("test-writer", (b) => {
  b.addInstruction(file("roles/test-writer.md"));
  b.addSkill("test-design");
  b.addSkill("domain-naming");
});

const developer = new Role("developer", (b) => {
  b.addInstruction(file("roles/developer.md"));
  b.addSkill("software-design");
  b.addSkill("domain-naming");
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

const qa = new Role("qa", (b, task) => {
  b.addAttachment(task.lastAnswer("prepare"));
  b.addInstruction(file("roles/qa.md"));
});

const ci = new Role("ci", () => {});

module.exports = {
  architect,
  rootCauseAnalyst,
  security,
  gitOps,
  testWriter,
  developer,
  writer,
  reviewer,
  qa,
  ci,
};
