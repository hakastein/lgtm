---
name: setup-lgtm
description: Configures LGTM workflows and settings for an owner or a repository.
disable-model-invocation: true
---

# Setting up LGTM

You describe the owner's process. A workflow is that process written as a finite state machine: settle first who does what, in which order, what each step can end with, what happens after each outcome and where the owner decides, and only then write the module. Software development is the process of the reference workflows; a process of another kind, such as writing a book, is described the same way with its own roles.

The result is the JavaScript workflow modules and YAML settings files described in [SETTINGS.md](SETTINGS.md), verified by `lgtm check`.

```
start ─▶ announce ─▶ explore ─▶ propose ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                             ▲                    │
                                             └────────────────────┘ failed: install or drop
```

## 1. Start

Run `lgtm config` and `lgtm workflow list`, and inspect the personal and repository settings and workflow paths in [SETTINGS.md](SETTINGS.md) on disk once — workflow discovery runs independently of `no settings`. When either command refuses with a problem, read the existing files and keep the refusal.

Classify the setup from that disk check:

- **First setup:** neither personal nor repository settings or workflow files exist.
- **New repository:** only personal settings or workflow files exist; those personal files are the starting point.
- **Change:** any repository settings or workflow file exists (even when `lgtm config` reports `no settings`); the files found are the starting point, and any refusal from `lgtm config` or `lgtm workflow list` is what the change fixes first.

## 2. Announce

- **First setup:** say so in a few words, stated as fact; the owner corrects it if wrong. Then tell, a short line per step, what you will look through, what you will propose, and what you will write. Name only what is already in your context; leave out what you read without asking.
- **New repository:** say so, naming the personal files found as the starting point, then tell, a short line per step, what you will look through in this repository, what you will propose, and what you will write.
- **Change:** name the settings and workflow files found and any refusal, then ask what the owner wants to change. Their answer decides which of steps 3–4 the change needs; tell the owner those steps, a short line each.

The owner answers in their own words. What they tell you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 3. Explore

Find what the setup needs and the starting point lacks:

- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them;
- every agent harness installed: whether it is logged in, the models it offers with their reasoning efforts, and how the orchestrator launches an agent in it;
- the directories each harness reads skills from, and every skill in them;
- the owner's agent memory and instructions: rules, model preferences, existing workflows and roles;
- every tool the owner's skills, memory and instructions call, set up for this repository or not;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules;
- what the repository's recent commits change: code, tests, documents, skills.

The step ends when every harness, skill, tool and relevant rule from memory and instructions has a line in the inventory.

## 4. Propose

Propose complete JavaScript workflow(s) and lean YAML settings for the developer's process in this repository from what step 3 found. Read the reference workflow files in `workflows/` next to this skill (`lgtm.d.ts`, `roles.js`, `task.js`, `supervised-task.js`, `acceptance.js`) for the LGTM SDK API: `Workflow`, `Step`, `Gate`, `Role` and `Role.slot`, `file`, `limit`, `REROUTED`, and the brief methods `addInstruction`, `addSkill`, `addAttachment`, `setSoul`, `addCommand`, `addLaunchInstruction`, `addHelper`, `resume`, and `setInteractive`, and `Workflow.setWorktree`.

Keep the shape of the reference: a ticket is built on `task`, which asks nothing until it is stuck, or on `supervised-task`, which brings the design and the code to the owner; the owner picks one per queue or ticket. Tickets merge into the default branch one by one, and a parent item whose tickets have merged is checked as a whole on `acceptance`. Fit the workflow(s) to what the repository's commits change: take the roles of the `lgtm` skill that the process needs, add custom roles or specialized workflows (for example a quick-fix or docs workflow reachable via `REROUTED`) where helpful, and leave out steps that have no work there. Show the owner:

- the inventory as bare names, so the owner sees what is missing;
- the page `lgtm workflow draw <name>` prints for each proposed workflow, saved to a file the owner can open, and next to it: each role with its slots, `models` and `harnesses` selectors, helpers, and `soul` (if any); required skills; the orchestrator's `soul` (the owner's own when their instructions say how they want to be spoken to, otherwise `SOUL.md` of the `lgtm` skill);
- every `addCommand` of the workflows, naming each program so the owner explicitly approves adding it to `allowed-programs`;
- proposed roles or skills that neither the owner nor LGTM has yet, for rules and recurring issues recorded in memory or instructions;
- preparation and cleanup: ask what the owner does before a task starts and after it ends (branch, working tree, test stands, boards or tracker, releases), and propose `git-ops` agent steps (`prepare.md`, `cleanup.md`, or custom instructions), with `addCommand` where a program's result helps the agents;
- `models`: the model of each role, with its `effort` where the owner wants another than the harness's default;
- `harnesses`: for every model in `models`, a harness that runs it at its `effort` and that the orchestrator can launch; a model without one never starts;
- `limits`: for each harness the roles spend, the percent of its `five_hour` and `seven_day` windows at which its roles pause;
- `hooks`, offered in one sentence by what they give: `lgtm report show` and `lgtm report serve` with time, tokens and cost by task, role and model, and the orchestrator reminded of its role in a long session and hearing of subscription windows near their limits. Hooks go to every harness the orchestrator and the roles run in.

A workflow holds only the process: a role's model comes from `models` and its harness from `harnesses` in YAML, never from workflow code, and `limits` hold a role's launches by its harness. Leave the rationale of the reference workflows to [PRINCIPLES.md](PRINCIPLES.md).

Every launch gets a fresh agent: it costs less than a continued one even with a warm prompt cache. Write `resume` only for a role whose agent the owner asked, unprompted, to keep between launches; then find out how each harness of that role continues an agent and keeps its prompt cache longest, and tell the owner what it costs. In a **Change**, name each `resume` the existing workflows hold and recommend removing it.

The message holds what the owner decides or did not know; a downside goes in where it hits this repository's work. Ask in prose for adjustments, each open question as the choice itself in one line with your recommendation. The step ends when the owner accepts the proposal.

## 5. Write

Write the JavaScript workflows and YAML settings to the locations in [SETTINGS.md](SETTINGS.md):

- **Workflows:** copy `workflows/lgtm.d.ts` and write the accepted workflow modules (such as `roles.js`, `task.js`, `supervised-task.js` and `acceptance.js`) into `<repo>/.lgtm/workflows/` (tracked in git for team workflows) or `~/.lgtm/workflows/` (for personal workflows shared across repositories). Repository workflows win on a name clash. When a root `.gitignore` or `.git/info/exclude` ignores `.lgtm/`, ask the owner to remove that rule: `lgtm run start` writes `.lgtm/.gitignore`, which tracks only `.lgtm/workflows/`, and a root rule would hide the workflows from git.
- **Repository YAML (`<repo>/lgtm.yaml`, in git):** portable repository settings such as `prices` and `soul` (when using a repository or `lgtm` skill soul). Never write `allowed-programs` here; `lgtm` refuses it in `<repo>/lgtm.yaml` and in a git-tracked `<repo>/lgtm.local.yaml`.
- **Personal (`~/.lgtm/lgtm.yaml`) or local (`<repo>/lgtm.local.yaml`, out of git) YAML:** machine- and owner-specific settings — `skill-dirs` (including the directory holding LGTM's own skills), `models`, `harnesses`, `soul` (for a personal soul), `hooks`, `limits`, and `allowed-programs`.

Outside a git repository, `<repo>` is the run directory of [SETTINGS.md](SETTINGS.md). Create any new role, step, skill, or soul files the owner accepted in step 4.

## 6. Hooks

In every harness named in `hooks`, add to the user's hooks alongside existing hooks:

- the command `lgtm hook <driver>`, with the driver from `lgtm hook --help`;
- on the prompt-arrival event and the turn-end event, where the harness has them.

If a harness asks to trust a new hook, ask the owner to trust it.

Run `lgtm run start` in the repository so hooks have a started run to record in, then run a short non-interactive session of each configured harness in the repository.

## 7. Check

Run `lgtm check`. Inspect any `WARN` lines for unlimited loops with the owner. For each `FAIL` line the owner chooses: install what is missing, add an approved program of an `addCommand` to `allowed-programs` in personal/local settings, or drop the entry. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 8. Show

Show the owner each written workflow and settings file, plus the output of `lgtm config` and `lgtm workflow list`.
