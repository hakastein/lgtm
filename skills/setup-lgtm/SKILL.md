---
name: setup-lgtm
description: Configures the LGTM pipeline for an owner or a repository.
disable-model-invocation: true
---

# Setting up LGTM

The result is the settings files described in [SETTINGS.md](SETTINGS.md), accepted by `lgtm config`.

```
start ─▶ announce ─▶ explore ─▶ propose ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                             ▲                    │
                                             └────────────────────┘ failed: install or drop
```

## 1. Start

Run `lgtm config`:

- It refuses with `no settings`: this is the first setup.
- It prints the settings: `sources` names the files found.
- It refuses with `no pipeline` or another problem: read the files of [SETTINGS.md](SETTINGS.md) that exist to see what is there, and keep the refusal.

Only the personal file exists: this is a new repository, with the personal file as its starting point. A file of the repository exists (`lgtm.yaml` or `lgtm.local.yaml`): this is a change, the files found are its starting point, and any refusal from `lgtm config` is what the change fixes first.

## 2. Announce

- **First setup:** say so in a few words, stated as fact; the owner corrects it if wrong. Then tell, a short line per step, what you will look through, what you will propose, what you will write. Name only what is already in your context; leave out what you read without asking, the repository's agent instructions among them.
- **New repository:** say so, naming the personal file found as the starting point, then tell, a short line per step, what you will look through in this repository, what you will propose, and what you will write.
- **Change:** name the settings files found and any refusal from `lgtm config`, then ask what the owner wants to change. Their answer decides which of steps 3–4 the change needs; tell the owner those steps, a short line each.

The owner answers in their own words. What they tell you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 3. Explore

Find what the setup needs and the starting point lacks:

- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them. The environment, the parent processes and the paths your skills load from tell them apart;
- every agent harness installed: whether it is logged in, the models it offers, how the orchestrator launches an agent in it — a child agent of the host, or a command — how such an agent is continued, and how it gets the longest prompt cache;
- the directories each harness reads skills from, and every skill in them;
- the owner's agent memory and instructions: rules, model preferences, existing workflows and roles;
- every tool the owner's skills, memory and instructions call, set up for this repository or not;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules;
- what the repository's recent commits change: code, tests, documents, skills.

The step ends when every harness, skill, tool and relevant rule from memory and instructions has a line in the inventory.

## 4. Propose

Propose a complete pipeline for the developer's process in this repository from what step 3 found. Read the reference `lgtm.yaml` (its place is in [SETTINGS.md](SETTINGS.md)) for the structure: steps, groups, limits, owner steps, and how a role is defined. Take the roles of the `lgtm` skill that the process needs, with their definitions, fit the steps to what the repository's commits change, add the owner's or new roles for it, and leave out any step that has no work there. Show the owner:

- the inventory as bare names, so the owner sees what is missing;
- the diagram `lgtm pipeline` draws from the proposed settings, with: each role with its performer, models and helpers; the mandatory tools and skills with their roles; the orchestrator's skills, and its soul: the owner's own when their memory or instructions say how they want to be spoken to, otherwise the `SOUL.md` of the `lgtm` skill; a `description` for each entry naming the skill, memory entry, instruction, tool, harness or repository rule it integrates;
- proposed roles or skills that neither the owner nor LGTM has yet, for rules and recurring issues recorded in memory or instructions: agents ignore memory easily, so rules that must hold belong in a role, a role's skill, or a mandatory tool check;
- preparation and cleanup: ask what the owner does before a task starts and after it ends (branch, working tree, test stands, boards or tracker, releases), and propose the step files (`prepare.md`, `cleanup.md`, or custom ones) and where cleanup sits in their workflow;
- for a pipeline with `persistent`, what continuing a kept agent and giving it the longest prompt cache takes in each harness (such as an agent definition of the harness), with those ways recorded in the owner's orchestrator skill;
- the limits: for each harness the roles spend, the percent of its `five_hour` and `seven_day` windows at which its roles stop;
- the hooks, offered in one sentence by what they give: `lgtm report` with time, tokens and cost by task, role and model, and the orchestrator hearing of subscription windows near their limits. The report sees a session only through the hook of its harness, so the hooks go to every harness the orchestrator and the roles run in.

A role's performer is any harness of the inventory: a child agent of the host on any of its models, or a command that runs another harness. A tool or skill is mandatory where agents skip it until forced. The tool that reaches the tracker or the code host goes to the roles that use it, with a skill on how this machine reaches the service: the owner's, or a short new one. Leave the rationale of the reference workflow to [PRINCIPLES.md](PRINCIPLES.md).

The message holds what the owner decides or did not know; a downside goes in where it hits this repository's work. Ask in prose for adjustments, each open question as the choice itself in one line with your recommendation. The step ends when the owner accepts the proposal.

## 5. Write

Write each entry to the file of [SETTINGS.md](SETTINGS.md) that holds it. The repository's file is in git and runs on every machine that checks the repository out. It holds the pipeline, the definition of every role it seats and of their helpers, `worktree`, `prices`, and tools the repository's build and tests run. A pipeline with an owner's step file goes to the local file whole; one that seats a role whose file or skills are the owner's goes there whole with that role.

Everything bound to one person or one machine goes to the personal file, or to the local file when it holds for this repository only: `models` at every level, `hooks`, `limits`, `harness`, `skill-dirs` outside the repository (including the directory that holds LGTM's own skills), the soul, the `SOUL.md` of the `lgtm` skill included, the owner's skills (on a role the repository's file defines, in the local file), command roles that run the owner's programs, and tools only the owner's way of working calls.

Outside a git repository, the repository's file is `lgtm.yaml` in the run's directory of [SETTINGS.md](SETTINGS.md). A changed entry stays in its file when the rule above keeps it there. Create any new role, step, skill or soul files the owner accepted in step 4.

## 6. Hooks

In every harness the settings name in `hooks`, add to the user's hooks, alongside the hooks already there:

- the command `lgtm hook <driver>`, with the driver of that harness from `lgtm hook --help`;
- on the event when a prompt arrives and the event when the agent ends its turn, where the harness has them.

A harness that asks to trust a new hook: the owner trusts it.

Then run `lgtm run start` in the repository, because a hook records only in a directory with a run. After it, run a short non-interactive session of each of these harnesses in the repository.

## 7. Check

Run `lgtm check`. For each failed check the owner chooses: install what is missing, or drop the entry from the settings. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 8. Show

Show the owner each file whole and what `lgtm config` prints.
