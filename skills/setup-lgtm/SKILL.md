---
name: setup-lgtm
description: Configures LGTM workflows and settings for an owner or a repository.
disable-model-invocation: true
---

# Setting up LGTM

The result is the JavaScript workflow modules and YAML settings files described in [SETTINGS.md](SETTINGS.md), verified by `lgtm check`.

```
start ─▶ announce ─▶ explore ─▶ propose ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                             ▲                    │
                                             └────────────────────┘ failed: install or drop
```

## 1. Start

Run `lgtm config` and `lgtm workflow list`, and check which settings files and workflow files exist on disk at the paths in [SETTINGS.md](SETTINGS.md):

- `lgtm config` refuses with `no settings` when none of the three YAML settings files exists; workflow discovery runs independently, so still check `lgtm workflow list` and the files on disk.
- `lgtm config` prints merged settings and `sources`; `sources` lists only layers that hold winning keys (an overridden file does not appear there), so check the settings files on disk directly as well.
- `lgtm config` or `lgtm workflow list` refuses with a problem: read the existing files of [SETTINGS.md](SETTINGS.md) to see what is there, and keep the refusal.

Classify the setup from the files found on disk:

- **First setup:** neither personal nor repository settings or workflow files exist.
- **New repository:** only personal settings or workflow files exist, and no repository files exist (`lgtm.yaml`, `lgtm.local.yaml`, or `lgtm/workflows/*.js`), with the personal files as the starting point.
- **Change:** any repository file exists (`lgtm.yaml`, `lgtm.local.yaml`, or `lgtm/workflows/*.js`), even when `lgtm config` reports `no settings`; the files found are the starting point, and any refusal from `lgtm config` or `lgtm workflow list` is what the change fixes first.

## 2. Announce

- **First setup:** say so in a few words, stated as fact; the owner corrects it if wrong. Then tell, a short line per step, what you will look through, what you will propose, and what you will write. Name only what is already in your context; leave out what you read without asking.
- **New repository:** say so, naming the personal files found as the starting point, then tell, a short line per step, what you will look through in this repository, what you will propose, and what you will write.
- **Change:** name the settings and workflow files found and any refusal, then ask what the owner wants to change. Their answer decides which of steps 3–4 the change needs; tell the owner those steps, a short line each.

The owner answers in their own words. What they tell you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 3. Explore

Find what the setup needs and the starting point lacks:

- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them;
- every agent harness installed: whether it is logged in, the models it offers, how the orchestrator launches an agent in it — a child agent of the host, or a command — how such an agent is continued, and how it gets the longest prompt cache;
- the directories each harness reads skills from, and every skill in them;
- the owner's agent memory and instructions: rules, model preferences, existing workflows and roles;
- every tool the owner's skills, memory and instructions call, set up for this repository or not;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules;
- what the repository's recent commits change: code, tests, documents, skills.

The step ends when every harness, skill, tool and relevant rule from memory and instructions has a line in the inventory.

## 4. Propose

Propose complete JavaScript workflow(s) and lean YAML settings for the developer's process in this repository from what step 3 found. Read the reference workflow files in `workflows/` next to this skill (`lgtm.d.ts`, `roles.js`, `task.js`) for the LGTM SDK API: `Role`, `State`, `State.owner`, `State.code`, `StateMachine`, `limit`, `reroute`, `REROUTED`, `brief.continue(task.lastBrief(...))`, `brief.soul(...)`, `sm.setWorktree(...)`, and `sm.addCheck(...)`.

Fit the workflow(s) to what the repository's commits change: take the roles of the `lgtm` skill that the process needs, add custom roles or specialized workflows (for example a quick-fix or docs workflow reachable via `REROUTED`) where helpful, and leave out steps that have no work there. Show the owner:

- the inventory as bare names, so the owner sees what is missing;
- the diagram `lgtm workflow draw <name>` draws for each proposed workflow, listing: each role with its slots, models selector, command/harness, helpers, and `soul` (if any); required skills and `sm.addCheck` tool checks; the orchestrator's `soul` (the owner's own when their instructions say how they want to be spoken to, otherwise `SOUL.md` of the `lgtm` skill);
- any `State.code` steps and `sm.addCheck` checks, naming every executable they invoke so the owner explicitly approves adding them to `allowed-programs`;
- proposed roles or skills that neither the owner nor LGTM has yet, for rules and recurring issues recorded in memory or instructions;
- preparation and cleanup: ask what the owner does before a task starts and after it ends (branch, working tree, test stands, boards or tracker, releases), and propose `git-ops` agent steps (`prepare.md`, `cleanup.md`, or custom instructions) or `State.code` steps;
- for workflows using `brief.continue(task.lastBrief(...))`, how continuing a kept agent and preserving prompt cache works in each harness;
- `limits`: for each harness the roles spend, the percent of its `five_hour` and `seven_day` windows at which its roles pause;
- `hooks`, offered in one sentence by what they give: `lgtm report` with time, tokens and cost by task, role and model, and the orchestrator hearing of subscription windows near their limits. Hooks go to every harness the orchestrator and the roles run in.

A role's performer is either a harness agent (selected via `models` in YAML) or a command (`brief.command(...)` in workflow JS, paired with `harnesses` in YAML when it spends a harness subscription). Leave the rationale of the reference workflow to [PRINCIPLES.md](PRINCIPLES.md).

The message holds what the owner decides or did not know; a downside goes in where it hits this repository's work. Ask in prose for adjustments, each open question as the choice itself in one line with your recommendation. The step ends when the owner accepts the proposal.

## 5. Write

Write the JavaScript workflows and YAML settings to the locations in [SETTINGS.md](SETTINGS.md):

- **Workflows:** copy `workflows/lgtm.d.ts` and write the accepted workflow modules (such as `roles.js` and `task.js`) into `<repo>/lgtm/workflows/` (committed in git for team workflows) or `<configDir>/lgtm/workflows/` (for personal workflows shared across repositories). Repository workflows win on a name clash.
- **Repository YAML (`<repo>/lgtm.yaml`, in git):** portable repository settings such as `prices` and `soul` (when using a repository or `lgtm` skill soul). Never write `allowed-programs` here; `lgtm` refuses it in `<repo>/lgtm.yaml` and in a git-tracked `<repo>/lgtm.local.yaml`.
- **Personal (`<configDir>/lgtm/lgtm.yaml`) or local (`<repo>/lgtm.local.yaml`, out of git) YAML:** machine- and owner-specific settings — `skill-dirs` (including the directory holding LGTM's own skills), `models`, `harnesses`, `soul` (for a personal soul), `hooks`, `limits`, and `allowed-programs`.

Outside a git repository, `<repo>` is the run directory of [SETTINGS.md](SETTINGS.md). Create any new role, step, skill, or soul files the owner accepted in step 4.

## 6. Hooks

In every harness named in `hooks`, add to the user's hooks alongside existing hooks:

- the command `lgtm hook <driver>`, with the driver from `lgtm hook --help`;
- on the prompt-arrival event and the turn-end event, where the harness has them.

If a harness asks to trust a new hook, ask the owner to trust it.

Run `lgtm run start` in the repository so hooks have a started run to record in, then run a short non-interactive session of each configured harness in the repository.

## 7. Check

Run `lgtm check`. Inspect any `WARN` lines for unlimited loops with the owner. For each `FAIL` line the owner chooses: install what is missing, add an approved program to `allowed-programs` in personal/local settings, or drop the entry. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 8. Show

Show the owner each written workflow and settings file, plus the output of `lgtm config` and `lgtm workflow list`.
