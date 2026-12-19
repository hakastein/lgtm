"use strict";

const { Role } = require("lgtm");

const writer = new Role("writer", (b) => {
  b.read("writer.md");
  b.skill("domain-naming");
});

const architect = new Role("architect", (b) => {
  b.read("architect.md");
  b.skill("domain-naming");
});

const lead = new Role("lead", (b) => {
  b.read("lead.md");
  b.skill("domain-naming");
});

const security = new Role("security", (b) => {
  b.read("security.md");
});

const gitOps = new Role("git-ops", (b) => {
  b.say("Perform the repository git and worktree operation described below.");
});

const testWriter = new Role("test-writer", (b) => {
  b.read("test-writer.md");
  b.skill("domain-naming");
});

const developer = new Role("developer", (b) => {
  b.read("developer.md");
  b.skill("domain-naming");
  b.helper(writer);
});

const reviewer = new Role("reviewer", (b) => {
  b.read("reviewer.md");
});

const qa = new Role("qa", (b) => {
  b.read("qa.md");
});

const ci = new Role("ci", (b) => {
  b.read("ci.md");
});

module.exports = {
  architect,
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
