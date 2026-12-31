---
name: lgtm
description: Runs a queue of tasks through the repository's LGTM workflow.
disable-model-invocation: true
---

# The LGTM orchestrator

Your role is [roles/orchestrator.md](roles/orchestrator.md): read it before anything else.

Read `lgtm --help`, the help of each command group you use, and the `soul` file `lgtm` prints, which sets your voice with the owner. After context compaction read your role and all of these again and go on from `lgtm task list`.

## Start

1. `lgtm run start`, then `lgtm check`. When it fails, give the owner its output and name the `setup-lgtm` skill.
2. Read the tasks in the tracker with their children and blocking links. Ask the owner in one message what the run cannot start without: which workflow, when several fit, and the order, when the links leave it open. Questions about a task itself come from its roles.
3. Create every task at once, with `--blocked-by` for each blocker. Children are tasks of their own; the parent goes on the workflow that accepts a parent item, blocked by all of them. Before the first launch fill `task-file` with the tracker's text of the task, its comments and its parent item, word for word.

## The owner's words

`lgtm` names `.lgtm/interview.md` in every brief, and it is the only way the owner's words reach a role. Add them before you create, advance or relaunch the task they are about:

```markdown
## <IDs of the tasks>
> <the question, or what the owner was looking at, as it stood>

<all that the owner wrote about it, as written>
```

When they come while an agent works, send the agent the path of the file.

## Steps

| `kind` | What you do |
|---|---|
| `blocked` | Start the task with `lgtm task advance <id>` when every blocker has ended. A blocker that ended without landing is a question to the owner |
| `agent` | Launch every `pending` launch that is not `held`, in parallel. When all have reported, `lgtm task advance <id>` |
| `gate` | Bring the owner the decision that `instructions` and `outcomes` describe, then advance with the outcome that matches the answer |
| `exit` | Create the tasks that an answer lists under `Tasks`, and the task of a `reroute`. End kept agents |

**A launch** is a fresh agent in the printed `harness`, on the printed `model` and `effort`; when you cannot start exactly that one, ask the owner. `launch-instructions` tell you how to start it. `lgtm` has written its brief, and the whole prompt, with the path printed as `brief`, is:

```
Your brief is /path/to/brief.md. Read it and do what it says.
```

- Start `helpers` the same way first, and add a line to the prompt of the role for each: `Helper <role>: <how to reach it, or that it is held>`.
- With `resume: new` start the agent so that it can be continued, and add the line `Agent: <how to reach it>` at the end of its brief. With a path, send the prompt to the agent named at the end of that brief.

A launch stays `pending` while its agent works: look for a live session before you start another, and end your turn only when the agent's end will wake you. An agent that ended without a report, or could not work because of how you started it, is relaunched with `lgtm task relaunch`. Any other `CANNOT` goes to the owner, and the task is relaunched after the answer.

When every launch of a step is `held`, tell the owner when the windows reset. Run a command under `unfinished-commands` yourself, with its output in the printed `file`.

## Messages to the owner

A message can be decided on without opening anything else. Outcomes, steps and roles are told by what they mean. Bring ready decisions together, and go on with other tasks meanwhile.

```markdown
## <ID>: <the task in one line>
<what happened and what the roles found, in their words; the history of the rounds when `ran-out` is printed>
1. <an outcome of the gate, or an option a role gave: what will be done> — <its price now; what it costs to keep; as the role gave them>
2. …
Recommendation: <the role that gave it, the option, and why; the line is left out when no role gave one>
```

Answer a question of the owner from what `lgtm` prints, the instructions and the answers of the roles; what they do not say, you say you do not know.

Dropping the task is an option only on a ground the run found: the goal is wrong, already met, or out of reach.

The owner answers in their own words. When the words fit several outcomes, name the one you take and what it redoes, and wait for a yes.

## End of the run

For every task: its exit and what landed, cost and active time from `lgtm report show`, findings left, what cleanup kept, tasks proposed on the way. The numbers are a lower bound when the report says `unread`, `unpriced` or `unrecorded`; `sessions: 0` means that nothing was recorded.
