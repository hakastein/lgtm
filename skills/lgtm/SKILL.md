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
2. Read the tasks in the tracker with their children and blocking links. Ask the owner in one message what is left open: which workflow, when several fit; the order; what only the owner can do. A subagent writes the questions and the answers, word for word, to `interview.md` in the run directory, and every later decision of the owner too.
3. Create every task at once, with `--blocked-by` for each blocker. Children are tasks of their own; the parent goes on the workflow that accepts a parent item, blocked by all of them. `task-file` holds the tracker's text, word for word.

## Steps

| `kind` | What you do |
|---|---|
| `blocked` | Start the task with `lgtm task advance <id>` when every blocker has ended. A blocker that ended without landing is a question to the owner |
| `agent` | Launch every `pending` launch that is not `held`, in parallel. When all have reported, `lgtm task advance <id>` |
| `gate` | Bring the owner a decision, then advance with the outcome that matches the answer |
| `exit` | Create the tasks that an answer lists under `Tasks`, and the task of a `reroute`. End kept agents |

**A launch** is a fresh agent in the printed `harness`, on the printed `model` and `effort`; when you cannot start exactly that one, ask the owner. Its brief is [templates/brief.md](templates/brief.md), filled in and saved at the printed `brief` path; the agent's prompt names that path. `launch-instructions` are for you. With `resume: new` start the agent so that it can be continued; with a path, send the new brief to the agent of that one. Helpers get a brief too, and their role gets the way to reach them.

A launch stays `pending` while its agent works: look for a live session before you start another, and end your turn only when the agent's end will wake you. An agent that ended without a report is relaunched with `lgtm task relaunch`. So is one that reported `CANNOT` for a missing fact you can supply; any other `CANNOT` goes to the owner.

When every launch of a step is `held`, tell the owner when the windows reset. A command under `unfinished-commands` is run by a subagent, which writes its output to the printed `file`.

## Messages to the owner

A message can be decided on without opening anything else. Outcomes, steps and roles are told by what they mean. Bring ready decisions together, and go on with other tasks meanwhile.

```markdown
## <ID>: <the task in one line>
<what happened and what the roles found, in their words; the history of the rounds when `ran-out` is printed>
1. <what will be done> — <its price now; what it costs to keep; as the role gave them>
2. …
Recommendation: <the option, whose recommendation it is, and why>
```

Dropping the task is an option only on a ground the run found: the goal is wrong, already met, or out of reach.

The owner answers in their own words. When the words fit several outcomes, name the one you take and what it redoes, and wait for a yes.

## End of the run

For every task: its exit and what landed, cost and active time from `lgtm report show`, findings left, what cleanup kept, tasks proposed on the way. The numbers are a lower bound when the report says `unread`, `unpriced` or `unrecorded`; `sessions: 0` means that nothing was recorded.
