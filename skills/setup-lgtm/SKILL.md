---
name: setup-lgtm
description: Configures the lgtm pipeline for an owner or a repository.
disable-model-invocation: true
---

# Setting up lgtm

The result is the settings files described in [SETTINGS.md](SETTINGS.md), accepted by `lgtm config`.

```
start ─▶ announce ─▶ explore ─▶ ask why ─▶ propose ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                                         ▲                    │
                                                         └────────────────────┘ failed: install or drop
```

## 1. Start

Run `lgtm config` and see which of the three files of [SETTINGS.md](SETTINGS.md) exist. They decide what this setup is:

| Found | Setup |
|---|---|
| no file | the first |
| the personal file; none in this repository | this repository |
| a file in this repository | a change |
| not in a git repository | personal |

The files found and any settings file the owner points to are the starting point.

## 2. Announce

Open with the setup of step 1 in a few words, stated as fact; the owner corrects it if wrong. Then tell, a short line per step, what you will look through, what you will ask, what you will write. Name only what is already in your context; leave out what you read without asking, the repository's agent instructions among them.

Offer to have subagents read the owner's session history for the problems of step 4, and ask which harnesses' history to read and on which model; the owner may tell their problems instead.

The owner answers in their own words. What they tell you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 3. Explore

Find what the setup needs and the starting point lacks:

- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them. The environment, the parent processes and the paths your skills load from tell them apart;
- every agent harness installed: whether it is logged in, the models it offers, how the orchestrator launches an agent in it — a child agent of the host, or a command;
- the directories each harness reads skills from, and every skill in them;
- every tool the owner's skills and instructions call;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules.

If the owner agreed to the history, launch one subagent per harness they named, on the model they named, with [history.md](history.md), the harness's journal directory and the skills and tools found. Their answers go to step 4.

The step ends when every harness, skill and tool you found has a line in the inventory.

## 4. Ask why

Ask the owner what they want lgtm for: what goes wrong in their work with agents now, what they want to stop doing by hand.

Put your own guesses beside the question: the problems the inventory and the history point to, each with what you saw and the part of lgtm that answers it, with its row of [PRINCIPLES.md](PRINCIPLES.md). The owner may not know it hurts: a tool their instructions demand and agents skip, a logged-in harness no agent works in, a rule repeated session after session, a run whose cost nobody sees. The owner confirms, drops or adds; the settings follow from that list.

## 5. Propose

Show the owner:

- each problem on the owner's list, and the settings that close it;
- the inventory whole: every harness with its models, every skill, every tool;
- the diagram from the [pipeline](../lgtm/SKILL.md) with the proposed settings: each role with its performer, models and helpers; the mandatory tools and skills with their roles; the orchestrator's skills; the file each entry goes in — personal, the repository's or local; a `description` for each entry;
- the hooks: what they give — the report of time, tokens and cost by task, role and model, and whether the orchestrator called `lgtm`; what they cost — a command on every prompt and every turn end of every session of the harness. For each harness, the file and the events they go in, and its driver in `hooks`.

A role's performer is any harness of the inventory: a child agent of the host on any of its models, or a command that runs another harness. A tool or skill is mandatory where agents skip it until forced; a tool agents reach for whenever they need it stays out of the settings.

Ask where the settings go, by the setup:

| Setup | Question |
|---|---|
| the first | this repository only, or every repository and this one |
| this repository | the repository's settings only, or the personal ones too |
| a change | which to change: this repository's settings, the local ones or the personal ones |

A personal setup writes the personal file. For this repository only, the owner's personal entries go to the local file.

Ask in prose, each open question with your recommendation, so the owner answers about the whole inventory. The step ends when the owner accepts the proposal.

## 6. Write

Write the files.

## 7. Hooks

In every harness the settings name in `hooks`, add to the user's hooks, alongside the hooks already there:

- the command `lgtm hook <driver>`, with the driver of that harness from `lgtm hook --help`;
- on the event when a prompt arrives and the event when the agent ends its turn, where the harness has them.

A harness that asks to trust a new hook: the owner trusts it.

Then run a short non-interactive session of each of these harnesses in the repository.

## 8. Check

Run `lgtm check`. For each failed check the owner chooses: install what is missing, or drop the entry from the settings. A harness in `hooks` without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 9. Show

Show the owner each file whole and what `lgtm config` prints.
