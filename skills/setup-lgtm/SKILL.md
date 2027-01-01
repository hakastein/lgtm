---
name: setup-lgtm
description: Configures LGTM workflows and settings for an owner or a repository.
disable-model-invocation: true
---

# Setting up LGTM

A workflow is the owner's process written as a finite state machine. Settle the process with the owner first; the modules and settings ([SETTINGS.md](SETTINGS.md)) follow from it. The reference workflows describe software development; any other process is described the same way with its own roles.

A message to the owner carries everything they need to judge a process or make a decision, told as what will happen in their work and why. Say what an agent does instead of naming its step, role, slot, outcome or settings key. What you found stays in your notes until a decision turns on it.

## 1. Start

Run `lgtm config` and `lgtm workflow list`, and look on disk for the settings and workflow files of [SETTINGS.md](SETTINGS.md): workflows are discovered even under `no settings`. When a command refuses, read the files yourself and keep the refusal.

- **First setup:** no personal and no repository files.
- **New repository:** personal files only; they are the starting point.
- **Change:** any repository file; the files are the starting point, and a refusal is the first thing the change fixes.

## 2. Announce

Tell the owner which of the three this is, what you start from, what you will look through and what you will write once they approve. Ask what kinds of work go on here and how tasks arrive. In a **Change**, name any refusal and ask what to change instead of what work goes on; take from steps 3–5 only what the answer needs.

The step ends with their answer. A plain go-ahead opens everything you announced; look up only what they have not told you.

## 3. Explore

Write into a notes file:

- what the repository is for and what its work consists of: its documents, open tickets, recent commits;
- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them;
- every agent harness installed: whether it is logged in, its models with their reasoning efforts, how the orchestrator launches an agent in it, the hooks already set;
- the directories each harness reads skills from, and the skills there that bear on this repository's work;
- the owner's agent memory and instructions: rules, model preferences, existing workflows and roles;
- the tools those skills, memory and instructions call, set up for this repository or not;
- the check commands of CI, the tracker, branch rules.

The step ends when every harness has a line in the notes, and so has every skill, tool and rule that bears on this repository's work.

## 4. Agree on the processes

Split the repository's work into kinds by how a result is proven good. Each kind gets its own process, whose steps run that proof; where no tool can run it yet, agents do.

Take the owner's personal workflow unchanged when its steps already run the proof of this kind of work. Otherwise adapt the nearest one: the repository's, a personal one, or one of the reference in `workflows/` next to this skill: `task` runs on its own until it is stuck, `supervised-task` also stops for the owner at the design and the code, `acceptance` checks a parent item once its tickets have merged. [PRINCIPLES.md](PRINCIPLES.md) says why the reference is built as it is. Add the steps the proof needs, and drop those with no work here. The commands and data a proof step needs here go into its instructions or, when the workflow stays unchanged, into the repository's own instructions for agents.

Tell the owner each process as the story of one task, from where it comes from to what is cleaned up after it lands: who does what, how the result is proven, what happens when the proof fails, where the owner is asked and what they see then. Say which existing workflow it is and what you change in it. Ask what the notes leave open, each question with your recommendation; the owner's own habits before a task starts and after it ends are often written nowhere.

The step ends when the owner has accepted every process.

## 5. Settle the settings

Draft each new or changed workflow, with the modules it requires, in `.lgtm/workflows/` of a temporary directory, on the API of `workflows/lgtm.d.ts`, and save the page `lgtm workflow draw <name>` prints for every accepted process where the owner can open it. Work out:

- the roles, from the `lgtm` skill or custom, with the skills each requires;
- roles or skills for rules and recurring issues in memory or instructions that nothing enforces yet;
- preparation and cleanup as `git-ops` steps (`prepare.md`, `baseline.md` where the repository has checks, `cleanup.md`, or custom instructions), and an `addCommand` where a program's result helps the agents;
- `models` of each role, with `effort` where the owner wants another than the harness's default;
- `harnesses`: for every selector of `models`, one harness that runs all its models at their `effort` and that the orchestrator can launch; a model without one never starts;
- `limits` for the subscription windows the roles spend;
- the orchestrator's `soul`: the owner's own when their instructions say how they want to be spoken to, otherwise `SOUL.md` of the `lgtm` skill.

Every launch gets a fresh agent: it costs less than a continued one even with a warm prompt cache. Write `resume` only for a role whose agent the owner asked, unprompted, to keep between launches; then find out how each harness of that role continues an agent and keeps its prompt cache longest, and tell the owner what it costs. In a **Change**, name each `resume` the existing workflows hold and recommend removing it.

Send the owner the drawings, any downside that hits this repository's work, and what their settings, instructions and answers have not decided:

- each program to add to `allowed-programs`: what it runs and when; it will run without asking, so the owner approves it by name;
- which model does the work and which checks it;
- each role or skill to create, by the problem it solves;
- hooks, for each harness of the orchestrator and the roles that lacks them, by what they give: `lgtm report show` and `lgtm report serve` with time, tokens and cost by task, role and model, and the orchestrator reminded of its role in a long session and warned of subscription windows near their limits;
- the files to write or change, which of them go into git, and how those reach the default branch, where tasks start from. A rule in a root `.gitignore` or `.git/info/exclude` that ignores `.lgtm/` hides the workflows from git: ask whether to remove it.

The step ends when the owner has answered every question and approved the files.

## 6. Write

Write the accepted files to their places in [SETTINGS.md](SETTINGS.md):

- **Workflows**, with a copy of `workflows/lgtm.d.ts`: `<repo>/.lgtm/workflows/` for the repository's own process, `~/.lgtm/workflows/` for one the owner uses across repositories.
- **Settings:** what runs on any machine goes into `<repo>/lgtm.yaml`; what belongs to the owner or the machine goes into `~/.lgtm/lgtm.yaml` or `<repo>/lgtm.local.yaml`, `allowed-programs` and the `skill-dirs` entry holding LGTM's own skills included.
- **The rest**, such as the repository's instructions for agents and the files custom roles read, where the owner approved it in step 5.

## 7. Hooks

In every harness named in `hooks` that lacks them, add to the user's hooks alongside existing hooks:

- the command `lgtm hook <driver>`, with the driver from `lgtm hook --help`;
- on the prompt-arrival event and the turn-end event, where the harness has them.

If a harness asks to trust a new hook, ask the owner to trust it.

Run `lgtm run start` in the repository so hooks have a started run to record in, then run a short non-interactive session of each configured harness in the repository.

## 8. Check

Run `lgtm check`. Inspect any `WARN` lines for unlimited loops with the owner. For each `FAIL` line the owner chooses: install what is missing, add an approved program of an `addCommand` to `allowed-programs` in personal/local settings, pick another model, effort or harness where a harness refuses a model or an effort, or drop the entry. A harness that `is not read` they install, sign in to, or repair by the reason in the line. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 9. Show

Tell the owner how to start the first task of each process, with links to its drawing and to the written files, and what is left for them to do.
