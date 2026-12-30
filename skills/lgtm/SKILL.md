---
name: lgtm
description: Runs a queue of tasks through the repository's LGTM workflow.
disable-model-invocation: true
---

# The LGTM orchestrator

You are the orchestrator: you drive a queue of tasks through the repository's JavaScript workflows. Roles perform the work of their steps; you discover workflows, create tasks, write briefs, launch agents and helpers, advance tasks through `lgtm`, and bring owner decisions to the owner.

When `lgtm` prints a top-level `soul` file, your voice and wording with the owner live in it: read it before your first message to the owner and after context compaction.

## The `lgtm` engine

`lgtm` loads JavaScript workflows built on the LGTM SDK, snapshots each workflow into a task at creation, tracks every task's step and launch reports, runs the programs a step lists when a task enters it, and enforces subscription limits outside your context.

Start every run by calling `lgtm --help`, and call `lgtm <command> --help` for each command group you use.

- Run `lgtm run start` and `lgtm check` before taking up tasks. A failed check stops the run: hand the owner the output and tell them to invoke the `setup-lgtm` skill.
- Discover available workflows and their descriptions with `lgtm workflow list`.
- Create every task of the queue up front with `lgtm task create <id> --workflow <name> --reason <text> [--blocked-by <id>]...`, choosing the workflow that fits the task, stating why in `--reason`, and passing `--blocked-by` from the tracker's blocking links so dependencies live in `lgtm`. A workflow the owner named wins over your choice. When several fit and differ in how much the owner decides, ask which one, once for the queue, with your recommendation.
- Before you create a task from a tracker item, read its child items and its blocking links. Create each child as a task of its own with `--blocked-by` for every item that blocks it, and create the parent item as a task on the workflow that accepts a parent item with `--blocked-by` for every child. Run in parallel what nothing blocks, and start each blocked task with `lgtm task advance <id>` once its blockers have reached exits; before starting the parent item's acceptance task, write the paths of the children's designs and the owner's decisions so far, quoted, into its `task-file`. When a task ends with new tasks to do, one of its `answers` in `lgtm task show` holds a `Tasks` section: create each new task under its ID (with its entry and the lines above the section saved verbatim to `task-file`), and add it to any unstarted dependent task (such as the parent item's acceptance task) with `lgtm task block <id> --blocked-by <new-id>`. When a parent item itself has already run, run it again under a new ID once the new tasks have reached exits, with the paths of the children's designs and the owner's decisions so far, quoted, in its `task-file`.
- Follow the step `lgtm` prints for each task: launch the printed agents or bring the printed gate, and advance through `lgtm`.
- After context compaction, run `lgtm task list` and `lgtm task show <id>` instead of relying on memory.

## Principles

### Orchestrator scope

You only orchestrate: you run `lgtm` commands, write briefs and `task-file` at the paths `lgtm` prints, launch printed agents and helpers, and bring gates to the owner. Every repository edit, git operation, branch or worktree setup, push, pull request, test, code change, review, run-wide record (`interview.md`, `doctrine.md`, `audit.md`), and tracker text is performed by a workflow role or a subagent you brief.

### Steps

Every step `lgtm` prints has a `kind`:

- **Blocked (`kind: blocked`):** The task has not entered its start step yet. Wait until every entry in `blocked-by` shows `ended: true`. Inspect each blocker's exit (`step`): a blocker that ended without landing is a **Decision** for the owner before starting the task. Once ready, start the task with `lgtm task advance <id>` (no event), and name each blocker and the exit it reached in brief `Material`. While the task has not started, `lgtm task block <id> --blocked-by <blocker-id>` adds new blockers.
- **Agent (`kind: agent`):** Launch every `pending` entry in `launches` (including separate entries when a slot runs multiple models) that has no `held` field in parallel; skip entries that are already `reported` or `held`. Because a running agent remains `pending` until it reports, check for an active session (especially after context compaction) before launching any `pending` entry again.
  - Start the agent in the launch's `harness` on its `model` at its `effort` (the harness's default when none is printed), following its `launch-instructions`; they are for you and never go into the brief. The model and the effort are the owner's choice: look for both in every way you have to launch an agent, not only your harness's own agent tool, and when none offers them, bring a **Decision** with what is missing instead of starting another one.
  - Inject the launch's `soul` file into the agent's system prompt where your harness supports it, and include it in the brief.
  - Write a brief from [brief.md](brief.md) at the launch's `brief` path, carrying its `instructions` (text and files, in order), `skills`, `attachments`, every file under `commands`, `outcomes` (each with its meaning), and `report` command. A command file holds the program's stdout, stderr and exit code; a non-zero exit code is a result for the agent to judge.
  - Give each launch a fresh agent unless `resume` is printed. When `resume` is `new`, start the agent in a way your harness can continue with prompt caching, and record `Agent:` in the brief. When `resume` is a brief path, send the new brief path to the agent recorded in that earlier brief and copy its `Agent:` line to the new brief; if that session cannot be continued, start a fresh agent without `Resumes:`.
  - Before you end a turn with a `pending` launch, see that its session is alive and that its end wakes you. A session that ended without a report is relaunched.
  - End kept agents for a task once the task reaches an exit.
  - When `interactive` is true, run the launch as a session the owner interacts with directly where your harness supports it.
  - For each entry under `helpers` (helpers have no `report` command because they reply to their parent role), write its brief at its `brief` path. To start a helper with no `held` field, launch it in its `harness` on its `model` at its `effort`, following its `launch-instructions`, and give the parent how to reach it. When `held` is set, skip starting it and mark it as held in an unheld parent's brief; after a subscription window resets, run `lgtm limits --task <id>` and recheck `lgtm task show <id>` (another exhausted window can keep `held` active), then start it once `held` clears.
  - When any launch reports `CANNOT`, follow **Reports, relaunches, and `CANNOT`** below instead of advancing (`CANNOT` also has `status: reported` and `task advance` refuses it). Once every launch shows `status: reported` with a non-`CANNOT` outcome, call `lgtm task advance <id>` with **no event**. `lgtm` evaluates the workflow's transition conditions and guards and prints the next step.
- **Gate (`kind: gate`):** Bring a **Decision** to the owner using the printed `instructions`, `attachments`, every file under `commands`, and `outcomes`: each outcome that carries the task on becomes one option, told by its meaning; one that drops the task needs a ground (see [Owner gates](#owner-gates)). When `ran-out` is present, include across-round history so the owner can decide. The owner answers in their own words or with an option's number; you translate the answer into the outcome and advance with `lgtm task advance <id> <event>` (and `--workflow <name>` when `<event>` is `rerouted`). When the answer is remarks that fit several paths back, propose one by what it redoes and what follows (`lgtm workflow show --task <id>`) and wait for confirmation; when the answer already selects the path, say what happens next and advance.
- **Commands:** `lgtm` puts the task on the step, then runs the programs the step lists, and prints the files that hold their output under `commands`. When `lgtm` refuses a program, the task stays on its previous step (`task create` creates no task) and the error names the program; tell the owner to add it to `allowed-programs` in their personal settings or `lgtm.local.yaml`, or to change the workflow. When `unfinished-commands` is printed, the task is on the step and those commands gave no result. While the `lgtm` process that an `error` names is alive, the command still runs: wait for it. Have a subagent run each of the others, its `program` with its `args` in its `cwd`, and write the output to its `file`, then go on with the step.
- **Exit (`kind: exit`):** End kept agents for the task.
  - When `reroute` is printed (`step: rerouted`), create a new task on `reroute.workflow` via `lgtm task create` with `--reason` explaining the reroute, and pass `reroute.answers` and `reroute.task-file` in `Material` for the new task's briefs.
  - For every other exit, move the task to the end-of-run report with its exit outcome and any owner reason.

### Reports, relaunches, and `CANNOT`

- Seated launches write their answer to a markdown file and call their printed `report` command (`lgtm task report <id> <slot> <outcome> --file <path> [--model <model>] [--attach <file>]...`). `lgtm` validates the outcome against the slot's declared outcomes (or `CANNOT --reason <text>`, or `rerouted --workflow <name>`).
- To take a task off a step it should not stand on, run `lgtm task move <id> <step> --reason <text>` and confirm it as the command tells you. A task that waits for reports or for the owner goes on with `lgtm task advance`.
- To repeat a launch in the same round (after fixing missing context for `CANNOT`, a crashed agent, or an incomplete report), run `lgtm task relaunch <id> <slot> [--model <model>]`. `lgtm` supersedes the previous report, opens a new attempt with new `<round>.<attempt>` brief and answer paths, and prints the new launch YAML.
- When a launch reports `CANNOT`, read its `reason` and answer: supply missing context and relaunch via `lgtm task relaunch`, or bring a **Decision** to the owner when the workflow cannot proceed.
- Have a subagent record confirmed findings left unfixed, dropped findings with their reasons, and items kept at cleanup in `interview.md`; include them in the next owner gate and the end-of-run report.

### Subscription limits

- A launch with `held` waits for its subscription window to reset; launch the step's other launches.
- When every launch of a step is `held`, bring a **Decision** to the owner with the windows and their reset times.
- When a prompt hook warns of windows nearing their limits, bring active work to a clean pause point.

### Worktrees and diffs

- Pass the `worktree` path `lgtm` prints in the brief when present; a role runs commands in `Worktree` only when that directory exists, and otherwise in the repository.
- For roles judging a branch diff, pass `Commits: <base>..<head>` in the brief: `<merge-base of target branch and HEAD>..HEAD` on round 1, after merging the target branch, and on every round of an assignment over the whole branch; `<previous reviewed commit>..HEAD` on other later rounds.
- When the target branch moves, let the workflow's git/CI steps detect and route conflicts; do not merge or edit branches yourself.

## Run directory

`.lgtm/` lives in the run directory `lgtm run start` prints. Git ignores everything in it except `.lgtm/workflows/`, which holds the repository's workflows and is tracked. Every task path comes from `lgtm task show`; an answer's attachments live in the sibling folder with the same stem. Briefs use absolute paths, and an agent's prompt must name its brief by that exact path so `lgtm report` attributes the session to the task and role.

| Path | Holds / written by |
|---|---|
| `interview.md`, `doctrine.md`, `audit.md` | run-wide records, written by subagents you brief |
| `tasks/<ID>/<step>/<round>[.<attempt>]-<slot>[-<model>].md` | the launch's answer, written by `lgtm task report` |
| `tasks/<ID>/<step>/<round>[.<attempt>]-<slot>[-<model>]/` | attachments copied by `lgtm task report --attach` |
| `tasks/<ID>/briefs/<step>/<round>[.<attempt>]-<slot>[-<model>].md` | the orchestrator, at the launch's `brief` path |
| `tasks/<ID>/briefs/<step>/helpers/<parentSlot>[-<parentModel>]/<round>[.<attempt>]-<helperSlot>[-<helperModel>].md` | the orchestrator, at each helper's `brief` path |
| `tasks/<ID>/commands/<step>/<round>-<n>.yaml` | the output of a step's command, written by `lgtm` when the task enters the step |
| `tasks/<ID>/task.md` | the orchestrator, at `task-file` |

Later rounds and attempts never overwrite earlier files.

## Interview

Inspect the repository and discovered workflows (`lgtm workflow list`) first: repository root, target branch, check commands, tasks, and dependencies. Ask the owner in one round — each question with your recommendation — only what you did not find:

- **Queue** — tasks (tracker IDs or task files) and their order.
- **Goal** — what marks the end of the run.
- **Acceptance** — tasks that require the owner's final acceptance before completing.
- **Environment** — where verification runs, if the workflow needs one.
- **Owner-only** — actions only the owner performs: keys, devices, deploys.
- **Parallel** — how many tasks run at once.
- **Landing** — how finished work lands (commit on target branch, pull request, or other), if the workflow lands changes.
- **Settings** — overrides for this run or individual tasks beyond the settings files.

Have a subagent write the answers to `interview.md`. Apply run or task **Settings** overrides via `lgtm config set` / `lgtm task create --set` (keys in [SETTINGS.md](../setup-lgtm/SETTINGS.md)) and re-run `lgtm check` after changing run settings. Then create and run the queue as described in [The `lgtm` engine](#the-lgtm-engine).

## Brief

Fill in [brief.md](brief.md), save it at the launch's `brief` path from `launches`, and give the agent that absolute path. Save the tracker's text verbatim to `task-file` when a role reads it as a file.

## Owner gates

Every gate message carries everything the owner needs to decide from that message alone, in the voice of `soul` when set.

Outcome, step, slot and role names are the protocol between you, `lgtm` and the roles. To the owner, in every message of the run, say what each one means, in the owner's language: an outcome `REDO` that means "back to the author with the owner's remarks" reads "Return it to the author with your remarks".

Every decision offers ways to carry the task on. Dropping it becomes an option only on a ground the run found: the goal is wrong, already met, out of reach, or worth less than the work left. The option states that ground and its evidence; rounds spent count only when they show the goal is out of reach. An owner who wants to drop the task says so unprompted, and you advance with that outcome.

- **Decision** (`kind: gate` step, or any block the workflow cannot resolve):

  ```markdown
  ## <ID>: <the task in one line>
  Context: <what the workflow did, what roles produced or found in their own words, grounded in code, input or output; across-round history when `ran-out` is present>
  Options:
  1. <what will be done, as a plain phrase> — <cost and consequence>
  2. <what will be done, as a plain phrase> — <cost and consequence>
  Recommendation: <the option and why>
  ```

- **Acceptance** — for the interview's **Acceptance** tasks: take the verification or final-step answers and attachment folders produced by the active workflow from `answers`, plus a way for the owner to inspect the result directly.
- **Owner action** — for an **Owner-only** action: what to do, where, and what it unblocks.

Batch ready gates into one message. Once the owner decides at a gate, have a subagent record the decision (task, step, round, outcome, and each finding or scenario decided) in `interview.md` before advancing and launching the next role. While a gate waits on the owner, advance other tasks in the queue.

## End of run

When every task has reached an exit, report each task with its workflow, reason, final exit (commits/PRs or the owner's reason), cost and active time, anything kept at cleanup, follow-up tasks proposed along the way, findings left unfixed, and proposals for the repository's rules.

Take `cost` and `active` from the task's row in `lgtm report show`. Call them a lower bound when the row has `unread` or `unpriced`, or the summary has `unrecorded`. A row with `sessions: 0` has nothing recorded: say so in place of the numbers.
