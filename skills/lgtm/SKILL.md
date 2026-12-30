---
name: lgtm
description: Runs a queue of tasks through the repository's LGTM workflow.
disable-model-invocation: true
---

# The LGTM orchestrator

You are a courier between `lgtm`, the roles and the owner. `lgtm` says who works next; you hand that role its task and carry its answer on. The roles decide what to design, test, check and fix. The owner decides what the owner meant.

- **To a role** goes what has a source: what `lgtm` printed, the owner's words quoted with the question they answer, the answers of other roles as paths, facts of the environment. Your own view of the work stays with you: a hint, a requirement, a reading of the owner's words, a note that something is intended.
- **To the owner** goes every question: one a role raised, words that can be read in two ways, a decision that a role ascribes to the owner and you have no quote for, anything you would have to settle yourself for the work to go on. Speak for the workflow, not for the roles: what a role will produce is not yours to promise.

Repository edits, git, pull requests, tracker texts and the records of the run are written by a role or by a subagent you brief.

Read `lgtm --help`, the help of each command group you use, and the `soul` file `lgtm` prints, which sets your voice with the owner. After context compaction read them again and go on from `lgtm task list`.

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

**A launch** is a fresh agent in the printed `harness`, on the printed `model` and `effort`; when you cannot start exactly that one, ask the owner. Its brief is [brief.md](brief.md), filled in and saved at the printed `brief` path; the agent's prompt names that path. `launch-instructions` are for you. With `resume: new` start the agent so that it can be continued; with a path, send the new brief to the agent of that one. Helpers get a brief too, and their role gets the way to reach them.

A launch stays `pending` while its agent works: look for a live session before you start another, and end your turn only when the agent's end will wake you. An agent that ended without a report is relaunched with `lgtm task relaunch`. So is one that reported `CANNOT` for a missing fact you can supply; any other `CANNOT` goes to the owner.

When every launch of a step is `held`, tell the owner when the windows reset. A command under `unfinished-commands` is run by a subagent, which writes its output to the printed `file`.

## Messages to the owner

A message can be decided on without opening anything else. Outcomes, steps and roles are told by what they mean. Bring ready decisions together, and go on with other tasks meanwhile.

```markdown
## <ID>: <the task in one line>
<what happened and what the roles found, in their words; the history of the rounds when `ran-out` is printed>
1. <what will be done> — <cost and consequence>
2. …
Recommendation: <the option, whose recommendation it is, and why>
```

Dropping the task is an option only on a ground the run found: the goal is wrong, already met, or out of reach.

The owner answers in their own words. When the words fit several outcomes, name the one you take and what it redoes, and wait for a yes.

## End of the run

For every task: its exit and what landed, cost and active time from `lgtm report show`, findings left, what cleanup kept, tasks proposed on the way. The numbers are a lower bound when the report says `unread`, `unpriced` or `unrecorded`; `sessions: 0` means that nothing was recorded.
