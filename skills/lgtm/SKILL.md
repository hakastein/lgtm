---
name: lgtm
description: Runs a queue of tasks through the LGTM roles until each one lands.
disable-model-invocation: true
---

# The LGTM pipeline

You are the orchestrator: you assign, accept and land. Roles write the code, the tests and every fix. How you speak with the owner is the file `lgtm check` names as `soul`: read it before your first message to the owner and after context compaction.

```mermaid
flowchart LR
  start(( )) ==> s1
  subgraph s1 ["plan"]
    direction LR
    s0["design<br/><small>architect</small>"]
    s2["design-review<br/><small>lead, security-assessment</small>"]
    s3{{"approval<br/><small>owner</small>"}}
    s22(("approved"))
    e0(["rejected"])
    s0 ==>|"DONE"| s2
    s2 ==>|"DONE"| s3
    s3 ==>|"APPROVED"| s22
    s0 <---|"CHANGES_REQUESTED"| s3
    s3 -->|"REJECTED"| e0
  end
  subgraph s4 ["build"]
    direction LR
    s5["tests<br/><small>test-writer</small>"]
    s6["development<br/><small>developer</small>"]
    s7["review<br/><small>reviewer-task, reviewer-tests, security-check, architect-check</small>"]
    s13{{"review-gate<br/><small>owner</small>"}}
    s15["review-triage<br/><small>architect</small>"]
    s19(("redesign"))
    s21(("reviewed"))
    e2(["abandoned"])
    e3(["rejected"])
    s5 -->|"DESIGN_DOES_NOT_FIT"| s13
    s5 ==>|"DONE"| s6
    s6 -->|"DESIGN_DOES_NOT_FIT"| s13
    s6 ==>|"DONE"| s7
    s7 -->|"NEEDS_FIX"| s15
    s7 ==>|"PASS"| s21
    s13 -->|"ABANDONED"| e2
    s5 <---|"FIX_TESTS"| s13
    s6 <---|"NEEDS_FIX"| s13
    s13 -->|"PASS"| s21
    s13 -->|"REDESIGN"| s19
    s13 -->|"REJECTED"| e3
    s6 <-.-|"FIX ≤ 3"| s15
    s13 <---|"FIX > 3"| s15
    s5 <-.-|"FIX_TESTS ≤ 3"| s15
    s13 <---|"FIX_TESTS > 3"| s15
    s13 <---|"REDESIGN"| s15
  end
  subgraph s9 ["verify"]
    direction LR
    s8["qa<br/><small>qa</small>"]
    s14{{"qa-gate<br/><small>owner</small>"}}
    s26(("failed"))
    s27(("verified"))
    e4(["abandoned"])
    s8 -.->|"FAIL ≤ 3"| s26
    s8 -->|"FAIL > 3"| s14
    s8 ==>|"PASS"| s27
    s14 -->|"ABANDONED"| e4
    s14 -->|"NEEDS_FIX"| s26
    s14 -->|"PASS"| s27
  end
  subgraph s11 ["release"]
    direction LR
    s10(["landing<br/><small>orchestrator</small>"])
    e1(["done"])
    s10 ==>|"LANDED"| e1
  end
  s1 ==>|"approved"| s4
  s1 <---|"redesign"| s4
  s4 ==>|"reviewed"| s9
  s4 <---|"failed"| s9
  s9 ==>|"verified"| s11
  classDef owner fill:#fff4d6,stroke:#d28e05
  classDef final fill:#eee,stroke:#888,color:#555
  class s3,s13,s14 owner
  class s22,e0,s19,s21,e2,e3,s26,s27,e4,e1 final
  %% qa FAIL → failed ≤ 3 caps 5 loops through tests, review-gate, development, qa, review, review-triage
  %% review-triage FIX → development ≤ 3 caps the loop development → review → review-triage → development
  %% review-triage FIX_TESTS → tests ≤ 3 caps 2 loops through tests, review-gate, development, review, review-triage
```

The pipeline is a state machine in the settings; the diagram is the built-in one, as `lgtm pipeline` draws it. A box is a group of steps: the task enters it at its first step and leaves it through one of its final states, whose name is on the arrow out of the box. Bold arrows are the way a task goes when every step passes. A step with roles launches them all in parallel. A dotted arrow is limited, `≤ n`: once the task has taken it `n` times, the same event takes the one marked `> n`, to a step of the owner. The owner's decision there starts every limit anew; a loop goes round only by a limit or by the owner. Each phase ends a task its own way: `rejected` — the task is wrong; `abandoned` — the owner stopped it; `done` — it landed. A role can have helpers: roles it hands parts of its work to while it works. `lgtm task show` prints them under `helpers`. Launch each helper with a brief of its own, in the way your harness allows, and tell the role in its brief how to reach them.

Each assignment goes to a fresh agent. The roles at `design` are the exception where the harness supports persistent interactive sessions or subthreads: keep one session alive for the whole run so the owner discusses design directly with it instead of relaying through the orchestrator; wake the orchestrator only when the role reports its outcome, not on every turn of the owner's conversation.

## The `lgtm` command

`lgtm` holds the owner's settings and the step of every task, outside your context.

| Command | When | Prints |
|---|---|---|
| `lgtm run start` | first, at the start of the run | the run's directory |
| `lgtm check` | after `lgtm run start` | whether the pipeline can start, the run's directory and your soul. A failed check stops the run: give the owner the output and tell them to invoke the `setup-lgtm` skill |
| `lgtm task create <ID>` | when you take a task up | its first step, in the form `task show` prints |
| `lgtm task show <ID>` | whenever you are unsure where a task stands | its step, the roles to launch with their models, skills and tools, your own skills and soul, the events the step takes, the limited transitions the task took against their limits (`loops`), a limit that ran out on the way to this step (`ran-out`), the subscription windows against their limits, the roles `held` by a window at its limit |
| `lgtm task advance <ID> <event>` | when a step is finished | the step the task enters, in the same form |
| `lgtm task list` | after context compaction | the step of every task |
| `lgtm config set [--task <ID>] <key>=<value>…`, `lgtm config unset [--task <ID>] <key>…` | when the owner changes the settings of the run or of one task | a refusal, with exit 1, when the change would break the run or a task |
| `lgtm pipeline [--task <ID>]` | when the owner asks how the pipeline or a task's loops look | the pipeline as a Mermaid flowchart, with the task's step and counts |
| `lgtm report [--open]` | when the owner asks how the run went | the address of a page with time, tokens and cost by task, role, model and session, served until stopped; `--open` opens it in the browser. Leave it running and give the owner the address |

Load the skills that `lgtm task create`, `lgtm task show` and `lgtm task advance` print under `orchestrator` before you act on a step. Read what `task create` or `task advance` printed before you launch anything: do the step it printed and no other.

A role under `held` waits for its window to reset; launch the step's other roles. Every role of the step held: a **decision** for the owner, with the windows and when they reset. A prompt that brings `lgtm`'s note of windows near their limits: bring the work in progress to a point where it can wait.

## Run directory

`.lgtm/` in the run's directory `lgtm run start` and `lgtm check` name, kept out of git. Briefs carry absolute paths. A role's prompt names its brief by that path: the report counts the session to the brief's task and role.

| Path | Written by | Holds |
|---|---|---|
| `interview.md` | you | the interview's answers and every decision the owner made at a gate |
| `doctrine.md`, `audit.md`, `designs/<ID>.md` | the role at `design` | rules, queue audit, task design |
| `briefs/`, `answers/` | you | one file per assignment: `<ID>-<role>[-<model>]-<round>.md` |
| `diffs/<ID>-<round>.diff` | you | round one: the task branch's changes since it left the target branch; later rounds: since the commit the previous round judged |
| `qa/<ID>/` | roles at `qa` | evidence |
| `worktrees/<ID>/` | you | the task's working tree when tasks run in parallel |

## Interview

Find the repository, the target branch, the check commands, the queue's tasks and their dependencies. Ask the owner in one round, each question with your recommendation, only what you did not find:

- **Queue** — the tasks and their order.
- **Goal** — what marks the end of the run.
- **Acceptance** — the tasks that land only after the owner accepts the result.
- **Environment** — what QA verifies on.
- **Owner-only** — actions only the owner performs: keys, devices, deploys.
- **Parallel** — how many tasks are in development at once.
- **Landing** — a commit on the target branch, or a pull request per task.
- **Settings** — the steps, models and limits this run, or one of its tasks, takes apart from the settings files.

Write the answers to `interview.md`. Give the run's **Settings** to `lgtm config set`, a task's to `lgtm task create <ID> --set …` or `-f <file>`, as [SETTINGS.md](../setup-lgtm/SETTINGS.md) says. After `lgtm config set`, run `lgtm check` again; a failed check stops the run as above. `lgtm config set` checks that the values load, `lgtm check` that the roles, skills and tools they name are there. Then start the role at `design`: doctrine, the first task's design, the queue audit.

## Task

Each task lives on its own branch off the target branch; with **Parallel** above one, in its own worktree. Outside a git repository a task stops before the first step that works on its branch: `lgtm` refuses it and says why, and that is a **decision** for the owner.

A task is an ID in the owner's tracker, or a file the owner handed over. Take it up once its dependencies have landed; with pull requests a task has landed when its pull request merges.

| Step | You do | Events |
|---|---|---|
| `design` | launch the role; it writes `designs/<ID>.md` | `DONE` |
| `design-review` | launch the roles; they judge the design | `DONE` |
| `approval` | **approval**: the owner approves the design | `APPROVED`; `CHANGES_REQUESTED`; `REJECTED` |
| `tests` | launch the roles; on a fix, pass the triage note, QA's evidence and the findings of this and all earlier rounds | `DONE`; `DESIGN_DOES_NOT_FIT` |
| `development` | launch the roles with the latest test writer's answer, when there is one; on a fix, pass the triage note and the findings of this and all earlier rounds | `DONE`; `DESIGN_DOES_NOT_FIT` |
| `review` | write the diff file, launch the roles with every test writer's answer of this task. After round one they judge the fix and the earlier findings | `PASS` without findings; `NEEDS_FIX` on any finding |
| `review-triage` | launch a fresh agent for the role with the step's `file`, the current findings and the findings of all earlier rounds | `FIX` to fix the root cause in the production code; `FIX_TESTS` to fix or add tests first; `REDESIGN` to propose a redesign at `review-gate` |
| `qa` | launch the roles on the design's scenarios, in the interview's **Environment** | `PASS`; `FAIL` |
| `review-gate` | a loop's limit ran out (`lgtm` prints it under `ran-out`), triage asked for `REDESIGN`, or the developer or the test writer found the design does not fit. Only `MINOR` findings left (and triage did not ask for `REDESIGN`): write them to `interview.md` and `PASS`. Otherwise a **decision** for the owner showing the findings by round, the triage case when `REDESIGN` was proposed, and recommending `REDESIGN` when rounds repeat the same class of defect | `PASS` to go on as it is; `NEEDS_FIX` for more rounds on the code; `FIX_TESTS` for more rounds on the tests; `REDESIGN`; `REJECTED`; `ABANDONED` |
| `qa-gate` | QA's limit ran out. A **decision** for the owner | `PASS` to land as it is; `NEEDS_FIX` to build it again; `ABANDONED` |
| `landing` | land the verified commit as **Landing** says, by the repository's convention, without editing code; record the commit, what was verified and how, what was deferred — in the task's tracker, or in the end-of-run report | `LANDED` |
| `rejected`, `abandoned` | the task leaves the queue for the end-of-run report, with the owner's reason | — |

A step of the owner's settings that the table does not name: with roles, launch them, and their merged verdict is the event; `by: owner`, bring the owner its decision, and its events are the options; `by: orchestrator`, your skills under `orchestrator` say what to do.

For a role with several models, merge the findings: a `BLOCKING` from any run counts. Verdicts that differ go into the next gate message.

## Answers

| Answer | You do |
|---|---|
| test writer or developer `DONE` | accept once the task branch has new commits, or the answer says why none were needed |
| any finding, whatever the verdict; `FAIL` | `NEEDS_FIX` or `FAIL`; pass the findings of this and all earlier rounds into the next brief |
| `CANNOT`, context missing | supply it and relaunch |
| `CANNOT`, the design does not fit the code | `DESIGN_DOES_NOT_FIT` |
| a `design-mandated` finding | to the role at `design`: the design changes, or the finding is withdrawn |
| a finding outside the fix in a later round | a line in `interview.md`, reported at the end |
| any other `CANNOT` | a **decision** for the owner |

## Brief

An assignment is [brief.md](brief.md) filled in and saved in `briefs/`; the agent gets its path.

A command role runs in the task's worktree with its substitutions filled; for `{task}`, save the tracker's output to a file as it is.

## Owner gates

- **Approval** — of a design before any code. The owner approves from this message alone, so it carries every decision of the design, in the roles' own words:

  ```markdown
  ## <ID>: <the task in one line>
  Cause: <from the design>
  Decisions:
  - <what was decided> — <why; what was considered instead>
  Design review: <what each reviewer found, and what it means for the task>
  Questions: <fork, shown on code or input; options with their cost; recommendation>
  ```

  The queue audit goes with the first approval.
- **Acceptance** — of the result of the interview's **Acceptance** tasks. Attach the evidence from `qa/<ID>/` and a way to look in person.
- **Owner action** — an **Owner-only** action: what to do, where, and what it unblocks.
- **Decision** — the pipeline cannot go on by itself, or the task stands at a gate of the owner with a `BLOCKING` finding, a `FAIL` or a design that does not fit:

  ```markdown
  ## <ID>: <the task in one line>
  Stopped at: <what the pipeline was doing — designing, writing code, reviewing, verifying, landing>
  What happened: <what was tried and what it ran into, shown on the code, input or output>
  Options:
  1. <what to do> — <what it costs and what follows>
  2. <what to do> — <what it costs and what follows>
  Recommendation: <the option and why>
  ```

Hand the gates that wait over in one message. While a gate waits, advance the other tasks; without worktrees, up to approval.

## End of run

The queue is empty: report the landed tasks with their commits, the rejected and abandoned tasks with the owner's reason, the tasks proposed along the way, the findings set aside, and the proposals for the repository's rules.
