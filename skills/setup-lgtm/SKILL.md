---
name: setup-lgtm
description: Configures the lgtm pipeline for an owner or a repository.
disable-model-invocation: true
---

# Setting up lgtm

The result is the settings files described in [SETTINGS.md](SETTINGS.md), accepted by `lgtm config`.

```
start ─▶ announce ─▶ explore ─▶ propose ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                             ▲                    │
                                             └────────────────────┘ failed: install or drop
```

## 1. Start

Run `lgtm config`. No file of [SETTINGS.md](SETTINGS.md) exists: this is the first setup. Any file exists: this is a change, and the files found are its starting point.

## 2. Announce

The first setup: say so in a few words, stated as fact; the owner corrects it if wrong. Then tell, a short line per step, what you will look through, what you will propose, what you will write. Name only what is already in your context; leave out what you read without asking, the repository's agent instructions among them.

A change: name the settings files found and ask what the owner wants to change. Their answer decides which of steps 3–4 the change needs; tell the owner those steps, a short line each.

The owner answers in their own words. What they tell you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 3. Explore

Find what the setup needs and the starting point lacks:

- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them. The environment, the parent processes and the paths your skills load from tell them apart;
- every agent harness installed: whether it is logged in, the models it offers, how the orchestrator launches an agent in it — a child agent of the host, or a command;
- the directories each harness reads skills from, and every skill in them;
- the owner's agent memory and instructions: rules, model preferences, existing workflows and roles;
- every tool the owner's skills, memory and instructions call;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules.

The step ends when every harness, skill, tool and relevant rule from memory and instructions has a line in the inventory.

## 4. Propose

Propose a complete pipeline for this repository from what step 3 found and what lgtm provides. Show the owner:

- the inventory whole: every harness with its models, every skill, every tool, the repository's CI and workflow, and the relevant rules from memory and instructions;
- the diagram from the [pipeline](../lgtm/SKILL.md) with the proposed settings: each role with its performer, models and helpers; the mandatory tools and skills with their roles; the orchestrator's skills; a `description` for each entry naming the skill, memory entry, instruction, tool, harness or repository rule it integrates;
- proposed roles or skills that neither the owner nor lgtm has yet, for rules and recurring issues recorded in memory or instructions: agents ignore memory easily, so rules that must hold belong in a role, a role's skill, or a mandatory tool check;
- the hooks (optional): what they give — the report of time, tokens and cost by task, role and model, and whether the orchestrator called `lgtm`; what they cost — a command on every prompt and every turn end of every session of the harness. For each harness, the file and the events they go in, and its driver in `hooks`.

A role's performer is any harness of the inventory: a child agent of the host on any of its models, or a command that runs another harness. A tool or skill is mandatory where agents skip it until forced; a tool agents reach for whenever they need it stays out of the settings. Leave built-in pipeline rationale to [PRINCIPLES.md](PRINCIPLES.md).

Ask in prose for adjustments, each open question with your recommendation, so the owner answers about the whole proposal. The step ends when the owner accepts the proposal.

## 5. Write

Write each entry to the file of [SETTINGS.md](SETTINGS.md) that holds its kind: the owner's models, harnesses, tools and habits to the personal file; what the team agrees for this repository to the repository's file. Outside a git repository everything goes to the personal file. A changed entry stays in its file. Create any new role or skill files the owner accepted in step 4.

## 6. Hooks

In every harness the settings name in `hooks`, add to the user's hooks, alongside the hooks already there:

- the command `lgtm hook <driver>`, with the driver of that harness from `lgtm hook --help`;
- on the event when a prompt arrives and the event when the agent ends its turn, where the harness has them.

A harness that asks to trust a new hook: the owner trusts it.

Then run a short non-interactive session of each of these harnesses in the repository.

## 7. Check

Run `lgtm check`. For each failed check the owner chooses: install what is missing, or drop the entry from the settings. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 8. Show

Show the owner each file whole and what `lgtm config` prints.
