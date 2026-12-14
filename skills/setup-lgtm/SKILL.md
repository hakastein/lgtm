---
name: setup-lgtm
description: Configures LGTM for an owner or a repository.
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

Run `lgtm config`. No file of [SETTINGS.md](SETTINGS.md) exists: this is the first setup. Any file exists: this is a change, and the files found are its starting point.

`lgtm config` refuses a file that holds a key which has moved, such as `pipeline`, and says where it went: move the key there, show the owner the change, and run `lgtm config` again. A moved workflow goes to `workflows.task`.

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
- every tool the owner's skills, memory and instructions call, set up for this repository or not;
- the hooks already set in each harness;
- the repository's CI config: check commands, the tracker, branch rules;
- what the repository's recent commits change: code, tests, documents, skills.

The step ends when every harness, skill, tool and relevant rule from memory and instructions has a line in the inventory.

## 4. Propose

Propose complete settings for this repository from what step 3 found and what LGTM provides. Fit them to what the repository's commits change: seat the roles that kind of change needs, add the owner's or new roles for it, and leave out a step that has no work there. A workflow that differs from the built-in `task` is written whole under `workflows.task` into the file it belongs to. Show the owner:

- the inventory as bare names, so the owner sees what is missing;
- the diagram `lgtm workflow` draws from the proposed settings, with: each role with its performer, models and helpers; the mandatory tools and skills with their roles; the orchestrator's skills, and its soul when the owner's memory or instructions say how they want to be spoken to; a `description` for each entry naming the skill, memory entry, instruction, tool, harness or repository rule it integrates;
- proposed roles or skills that neither the owner nor LGTM has yet, for rules and recurring issues recorded in memory or instructions: agents ignore memory easily, so rules that must hold belong in a role, a role's skill, or a mandatory tool check;
- the limits: for each harness the roles spend, the percent of its `five_hour` and `seven_day` windows at which its roles stop;
- the hooks, offered in one sentence by what they give: `lgtm report` with time, tokens and cost by task, role and model, and the orchestrator hearing of subscription windows near their limits. The report sees a session only through the hook of its harness, so the hooks go to every harness the orchestrator and the roles run in.

A role's performer is any harness of the inventory: a child agent of the host on any of its models, or a command that runs another harness. A tool or skill is mandatory where agents skip it until forced. The tool that reaches the tracker or the code host goes to the roles that use it, with a skill on how this machine reaches the service: the owner's, or a short new one. Leave why LGTM is built as it is to [PRINCIPLES.md](PRINCIPLES.md).

The message holds what the owner decides or did not know; a downside goes in where it hits this repository's work. Ask in prose for adjustments, each open question as the choice itself in one line with your recommendation. The step ends when the owner accepts the proposal.

## 5. Write

Write each entry to the file of [SETTINGS.md](SETTINGS.md) that holds it. The repository's file is in git and runs on every machine that checks the repository out. It takes an entry that works on any machine with LGTM installed, or that names what the repository's development needs anyway: the workflows, roles whose files and skills come with LGTM or the repository, tools the repository's build and tests run.

Everything bound to one person or one machine goes to the personal file, or to the local file when it holds for this repository only: `models` at every level, `hooks`, `limits`, `harness`, `skill-dirs` outside the repository, the soul, the owner's skills, command roles that run the owner's programs, and tools only the owner's way of working calls.

Outside a git repository, the repository's file is `lgtm.yaml` in the run's directory of [SETTINGS.md](SETTINGS.md). A changed entry stays in its file when the rule above keeps it there. Create any new role, skill or soul files the owner accepted in step 4.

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
