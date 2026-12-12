---
name: setup-lgtm
description: Configures the lgtm pipeline for an owner or a repository.
disable-model-invocation: true
---

# Setting up lgtm

The result is the settings files described in [SETTINGS.md](SETTINGS.md), accepted by `lgtm config`.

```
announce ─▶ explore ─▶ ask why ─▶ propose ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                                ▲                    │
                                                └────────────────────┘ failed: install or drop
```

## 1. Announce

Before you read anything, tell the owner the steps below, a line each: what you will look through on their machine, what you will ask, what you will write and where. Invite them to tell you now what they use, where to look and what to leave alone. What they tell you counts as found; look only for the rest, and only where they allow. The step ends with their answer.

## 2. Explore

Find each by looking:

- what `lgtm config` prints, and any settings file the owner points to as a starting point;
- the host you run in: a harness itself, or an application that runs several harnesses and launches agents in them. The environment, the parent processes and the paths your skills load from tell them apart;
- every agent harness installed: whether it is logged in, the models it offers, how the orchestrator launches an agent in it — a child agent of the host, or a command;
- the directories each harness reads skills from, and every skill in them;
- every tool the owner's skills and instructions call;
- the hooks already set in each harness;
- the repository's agent instructions and CI config: check commands, the tracker, branch rules;
- with the owner's permission, their session history where the harnesses keep it: what they demand again and again, which tools and skills agents skipped until told.

The step ends when every harness, skill and tool you found has a line in the inventory.

## 3. Ask why

Ask the owner what they want lgtm for: what goes wrong in their work with agents now, what they want to stop doing by hand.

Put your own guesses beside the question: the problems the inventory points to, each with what you saw and the part of lgtm that answers it, with its row of [PRINCIPLES.md](PRINCIPLES.md). The owner may not know it hurts: a tool their instructions demand and agents skip, a logged-in harness no agent works in, a rule repeated session after session, a run whose cost nobody sees. The owner confirms, drops or adds; the settings follow from that list.

## 4. Propose

Show the owner:

- each problem on the owner's list, and the settings that close it;
- the inventory whole: every harness with its models, every skill, every tool;
- the diagram from the [pipeline](../lgtm/SKILL.md) with the proposed settings: each role with its performer, models and helpers; the mandatory tools and skills with their roles; the orchestrator's skills; the file each entry goes in — personal, the repository's or local; a `description` for each entry;
- the hooks you will add to each harness, and the file of each.

A role's performer is any harness of the inventory: a child agent of the host on any of its models, or a command that runs another harness. A tool or skill is mandatory where agents skip it until forced; a tool agents reach for whenever they need it stays out of the settings.

Ask in prose, each open question with your recommendation, so the owner answers about the whole inventory. The step ends when the owner accepts the proposal.

## 5. Write

Write the files.

## 6. Hooks

In every harness the owner runs agents in, add to the user's hooks, alongside the hooks already there:

- the command `lgtm hook <driver>`, with the driver of that harness from `lgtm hook --help`;
- on the event when a prompt arrives and the event when the agent ends its turn, where the harness has them.

A harness that asks to trust a new hook: the owner trusts it.

Then run a short non-interactive session of each harness in the repository.

## 7. Check

Run `lgtm check`. For each failed check the owner chooses: install what is missing, or drop the entry from the settings. A harness without events or without requests read fails on its hook. The step ends when `lgtm check` exits 0.

## 8. Show

Show the owner each file whole and what `lgtm config` prints.
