---
name: setup-lgtm
description: Configures LGTM workflows and settings for an owner or a repository.
disable-model-invocation: true
---

# Setting up LGTM

You describe the owner's process. A workflow is that process written as a finite state machine: settle first who does what, in which order, what each step can end with, what happens after each outcome and where the owner decides, and only then write the module. Software development is the process of the reference workflows; a process of another kind, such as writing a book, is described the same way with its own roles.

The result is the JavaScript workflow modules and YAML settings files described in [SETTINGS.md](SETTINGS.md), verified by `lgtm check`.

```
start ─▶ announce ─▶ explore ─▶ agree on processes ─▶ settle settings ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                                                          ▲                    │
                                                                          └────────────────────┘ failed: install or drop
```

## What the owner reads

Every message is a short letter about the owner's work, in the owner's language and in full sentences: at most 350 words, clear on one reading. It says what will happen to a task and what the owner has to decide. A finding goes in where a process or a decision depends on it; the rest stays in your notes.

Say what a step, role, outcome or skill does: "a second agent runs the new tests and confirms they fail". The names the owner sees are those of their own product and the ones they type, open or approve: a workflow, a program, a file, a model. The owner opens the drawing and the files for the rest.

## 1. Start

Run `lgtm config` and `lgtm workflow list`, and inspect the personal and repository settings and workflow paths in [SETTINGS.md](SETTINGS.md) on disk once — workflow discovery runs independently of `no settings`. When either command refuses with a problem, read the existing files and keep the refusal.

Classify the setup from that disk check:

- **First setup:** neither personal nor repository settings or workflow files exist.
- **New repository:** only personal settings or workflow files exist; those personal files are the starting point.
- **Change:** any repository settings or workflow file exists (even when `lgtm config` reports `no settings`); the files found are the starting point, and any refusal from `lgtm config` or `lgtm workflow list` is what the change fixes first.

## 2. Announce

Say in a few sentences which setup this is, what you start from, what you will look through, and that the owner approves the processes before anything is written; name only what step 1 found or what is already in your context. Then ask one question:

- **First setup** and **New repository:** what kinds of work go on here and how tasks arrive.
- **Change:** what the owner wants to change, after naming any refusal. Their answer decides which of steps 3–5 the change needs.

What the owner tells you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 3. Explore

Find what the setup needs and the starting point lacks, and keep the findings as notes in a temporary file:

- what the repository is for and what its work consists of: its documents, its open issues or tickets, and what its recent commits change;
- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them;
- every agent harness installed: whether it is logged in, the models it offers with their reasoning efforts, and how the orchestrator launches an agent in it;
- the directories each harness reads skills from, and every skill in them;
- the owner's agent memory and instructions: rules, model preferences, existing workflows and roles;
- every tool the owner's skills, memory and instructions call, set up for this repository or not;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules.

The step ends when every harness, skill, tool and relevant rule from memory and instructions has a line in the notes.

## 4. Agree on the processes

Name the kinds of work the repository has. Two kinds are different when their results are proven in different ways: code by its tests, a skill by agents trying it on real tasks, a chapter by its readers. Each kind gets a process built around its proof; when the tool for that proof does not exist yet, agents do the proving as steps of the process.

For each kind take the owner's personal workflow unchanged when its steps cover the work and the proof; otherwise adapt the nearest one, personal or from the reference in `workflows/` next to this skill. The reference builds a ticket on `task`, which asks nothing until it is stuck, or on `supervised-task`, which brings the design and the code to the owner; tickets merge into the default branch one by one, and `acceptance` checks a parent item as a whole once its tickets have merged. When you adapt, add the steps the proof needs and leave out steps that have no work in this repository. How the proof is run goes into the instructions of its step or, under an unchanged workflow, into the repository's own instructions for agents.

Send the owner the processes:

```
<What this repository produces, and the kinds of work that follow from it: one or two sentences.>

**<Kind of work>** (`<workflow>`) — <which tasks go this way>.
<The story of one task, 4–8 sentences: what it starts from, who does what and in which order, how the result
is proven to work, what happens when the proof fails, where you are asked and what you see then, how it lands.>
<One sentence: your existing workflow as it is, your existing one with a named change, or a new one.>

1. <An open choice about the processes> — I recommend <option>, because <reason>.
```

When a process comes both on autopilot and supervised, tell the one you recommend and add one sentence on where the other differs. Ask what the owner does before a task starts and after it ends (branch, working tree, test stands, boards or tracker, releases) where the notes leave it open.

When the owner corrects a process, send that one again whole. The step ends when the owner has accepted every process.

## 5. Settle the settings

Draft each new or changed workflow as a module in `.lgtm/workflows/` of a temporary directory the owner can open files from, on the API in `workflows/lgtm.d.ts` and after the example of the reference modules. Save the page `lgtm workflow draw <name>` prints for every accepted process. Work out for them:

- the roles: those of the `lgtm` skill that the process needs, and custom ones, with the skills each requires;
- new roles or skills for rules and recurring issues recorded in memory or instructions that nothing enforces yet;
- preparation and cleanup as `git-ops` agent steps (`prepare.md`, `cleanup.md`, or custom instructions), and an `addCommand` where a program's result helps the agents;
- `models`: the model of each role, with its `effort` where the owner wants another than the harness's default;
- `harnesses`: for every model in `models`, a harness that runs it at its `effort` and that the orchestrator can launch; a model without one never starts;
- `limits`: for each harness the roles spend, the percent of its subscription windows at which its roles pause;
- the orchestrator's `soul`: the owner's own when their instructions say how they want to be spoken to, otherwise `SOUL.md` of the `lgtm` skill.

A workflow holds only the process: a role's model comes from `models` and its harness from `harnesses` in YAML, never from workflow code, and `limits` hold a role's launches by its harness. Leave the rationale of the reference workflows to [PRINCIPLES.md](PRINCIPLES.md).

Every launch gets a fresh agent: it costs less than a continued one even with a warm prompt cache. Write `resume` only for a role whose agent the owner asked, unprompted, to keep between launches; then find out how each harness of that role continues an agent and keeps its prompt cache longest, and tell the owner what it costs. In a **Change**, name each `resume` the existing workflows hold and recommend removing it.

What the owner's settings, instructions and answers already decide is decided. Send the links to the drawings and, one or two sentences each, only what is left:

- each program not yet in `allowed-programs`: what it runs, when, and that it runs without asking; the owner approves it by name;
- which model does the work and which checks it, where the owner's settings leave it open;
- each role or skill you would create, by the problem it solves;
- hooks, in harnesses that lack them, by what they give: `lgtm report` with time, tokens and cost by task, role and model, and the orchestrator reminded of its role in a long session and hearing of subscription windows near their limits. Hooks go to every harness the orchestrator and the roles run in;
- the files you will write or change, and whether they go into git;
- a downside that hits this repository's work.

Put each open question as the choice itself with your recommendation; with none open, ask for the go-ahead to write. The step ends when the owner has answered.

## 6. Write

Write the JavaScript workflows and YAML settings to the locations in [SETTINGS.md](SETTINGS.md):

- **Workflows:** copy `workflows/lgtm.d.ts` and write the accepted workflow modules (such as `roles.js`, `task.js`, `supervised-task.js` and `acceptance.js`) into `<repo>/.lgtm/workflows/` (tracked in git for team workflows) or `~/.lgtm/workflows/` (for personal workflows shared across repositories). Repository workflows win on a name clash. When a root `.gitignore` or `.git/info/exclude` ignores `.lgtm/`, ask the owner to remove that rule: `lgtm run start` writes `.lgtm/.gitignore`, which tracks only `.lgtm/workflows/`, and a root rule would hide the workflows from git.
- **Repository YAML (`<repo>/lgtm.yaml`, in git):** portable repository settings such as `prices` and `soul` (when using a repository or `lgtm` skill soul). Never write `allowed-programs` here; `lgtm` refuses it in `<repo>/lgtm.yaml` and in a git-tracked `<repo>/lgtm.local.yaml`.
- **Personal (`~/.lgtm/lgtm.yaml`) or local (`<repo>/lgtm.local.yaml`, out of git) YAML:** machine- and owner-specific settings — `skill-dirs` (including the directory holding LGTM's own skills), `models`, `harnesses`, `soul` (for a personal soul), `hooks`, `limits`, and `allowed-programs`.

Outside a git repository, `<repo>` is the run directory of [SETTINGS.md](SETTINGS.md). Create the other files the owner accepted in step 5.

## 7. Hooks

In every harness named in `hooks`, add to the user's hooks alongside existing hooks:

- the command `lgtm hook <driver>`, with the driver from `lgtm hook --help`;
- on the prompt-arrival event and the turn-end event, where the harness has them.

If a harness asks to trust a new hook, ask the owner to trust it.

Run `lgtm run start` in the repository so hooks have a started run to record in, then run a short non-interactive session of each configured harness in the repository.

## 8. Check

Run `lgtm check`. Inspect any `WARN` lines for unlimited loops with the owner. For each `FAIL` line the owner chooses: install what is missing, add an approved program of an `addCommand` to `allowed-programs` in personal/local settings, or drop the entry. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 9. Show

Tell the owner, for each process, what to say to start its first task, with a link to its drawing; then link the written files and name what is left for the owner to do.
