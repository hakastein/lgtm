---
name: setting-up-lgtm
description: Configures the lgtm pipeline for an owner or a repository.
disable-model-invocation: true
---

# Setting up lgtm

The result is the settings files described in [SETTINGS.md](SETTINGS.md), accepted by `lgtm config`.

```
explore ─▶ present ─▶ ask ─▶ write ─▶ hooks ─▶ lgtm check ─▶ show
                                ▲                  │
                                └──────────────────┘ gap: install or drop
```

## 1. Explore

Find:

- what `lgtm config` prints, and any settings file the owner points to as a starting point;
- the directories this harness reads skills from, the models it can launch a child agent on, and other agent CLIs that are logged in;
- installed tools the owner's skills call;
- the harnesses the owner runs agents in, and the hooks already set in each;
- the repository's agent instructions and CI config: check commands, the tracker, branch rules;
- with the owner's permission, their session history where the harness keeps it: what they demand again and again.

## 2. Present

Show the owner the diagram from the [pipeline](../running-lgtm/SKILL.md) with what is already configured: each role with its performer and model, then the tools and the orchestrator's skills. Answer "why is it built this way" with the matching row of [PRINCIPLES.md](PRINCIPLES.md).

## 3. Ask

One round, only about what exploration did not settle, each question with your recommendation:

1. The pipeline: which roles work at each step — the built-in ones, fewer, or the owner's own.
2. Who performs each role: an agent on which model, or a command; which helpers it hands parts of its work to.
3. Which skills and tools are mandatory, and for whom.
4. How the run is led — branches, limits, what goes into the tracker: which of the owner's skills says it. Without one, write it as a skill in the owner's skill directory.
5. A `description` for each entry: what it is for.
6. Where each entry goes: the personal file, the repository's, or the local one.

## 4. Write

Write the files.

## 5. Hooks

In every harness the owner runs agents in, add to the user's hooks, alongside the hooks already there:

- the command `lgtm hook <driver>`, with the driver of that harness from `lgtm hook --help`;
- on the event when a prompt arrives and the event when the agent ends its turn, where the harness has them.

A harness that asks to trust a new hook: the owner trusts it.

Then run a short non-interactive session of each harness in the repository.

## 6. Check

Run `lgtm check`. For each gap the owner chooses: install what is missing, or drop the entry from the settings. A harness without events or without requests read is a gap in its hook. The step ends when `lgtm check` exits 0.

## 7. Show

Show the owner each file whole and what `lgtm config` prints.
