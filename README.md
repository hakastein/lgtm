# LGTM

Describe a process once, and agents run it while you decide where it matters.

**LGTM is about the process.** A workflow says who does what, in which order, what each step can end with, and where the owner decides. The finite state machine is the form the process is written in: steps are states, outcomes choose the next one. Software development is the process this repository ships workflows for. Writing a book, preparing an article or handling a request fits the same form: name the steps, the roles, the outcomes, and what happens after each.

The reference workflows describe a software development life cycle. You hand over tickets: a queue, or a parent item, such as an epic, with its children. For each ticket an architect decides how the code is divided for the change, and what each solution costs to keep, and agents write the tests and the code, review it, use the result like its consumer, run CI and merge it into the default branch. Before anything they find is fixed, a separate agent finds its source, so a wrong structure is replaced instead of patched. You pick how closely to watch: hear only from a ticket that got stuck, or review the code of every one. A finished parent item is checked as a whole, and you decide whether it is ready for a release.

Each workflow is a JavaScript module built on the LGTM SDK (`require("lgtm")`) that says only what the process is, while the model, effort and harness of every role, limits, hooks, and allowed programs live in lean YAML settings. `lgtm` snapshots every task's workflow at creation, validates declared outcomes on every report, enforces transition order and loop limits, runs the programs a step lists when a task enters it, and checks your setup before a run starts.

The reference is three workflows in [skills/setup-lgtm/workflows/](skills/setup-lgtm/workflows/), with their roles in [roles.js](skills/setup-lgtm/workflows/roles.js):

| Workflow | Use it | Steps | You decide |
|---|---|---|---|
| [`task`](skills/setup-lgtm/workflows/task.js) | for a ticket you leave to the agents | architecture, architecture review, tests, development, review, QA, CI, merge into the default branch | only when it is stuck |
| [`supervised-task`](skills/setup-lgtm/workflows/supervised-task.js) | for a ticket whose code you want to control | the same, with a threat assessment, owner approval of the architecture, a security check and owner code review | the architecture, then the code of the pull request |
| [`acceptance`](skills/setup-lgtm/workflows/acceptance.js) | for a parent item, once all its tickets have merged | QA, architecture and security checks of the whole; what fails becomes new tasks | whether the whole is ready for a release |

Tickets merge into the default branch one by one, and each leaves it working: an unfinished behaviour stays out of the users' reach, and a breaking change keeps the old form beside the new one until a later ticket removes it. A parent item too invasive for that says in its text that its tickets share a branch of their own; `acceptance` then brings that branch as one pull request.

The `task` workflow, drawn by `lgtm workflow draw task --format svg`:

<a href="https://hakastein.github.io/lgtm/">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/workflow-dark.svg">
    <img alt="One pass of a task through the reference workflow: prepare, architecture, architecture-review, tests, build, release and cleanup, with one return from architecture-review to architecture" src="docs/workflow-light.svg">
  </picture>
</a>

The picture plays one pass of a task. On the [interactive page](https://hakastein.github.io/lgtm/), open a nested workflow and select a step or a line to see its outcomes, what they mean and where they lead.

Nothing that `review` or `qa` finds is fixed before `root-cause` has read it. That step drops what is not real and names the source of the rest: a mistake goes to `development` or `tests`, a wrong structure to `architecture`, and what your architecture does not allow to fix comes to you at `stuck`. Every real finding is fixed, minor ones too, while rounds are left. When they run out, `open-findings` lets a ticket with only minor findings go on and brings one with a blocking finding to you. A minor fix found by CI goes to `developer` at `minor-fix` and back to `ci`; a larger one, or a conflict with the target branch, returns to `development` and is reviewed.

## Why

- **Your process in real code.** Define steps, roles, dynamic briefs, multi-role outcome predicates, and runtime task guards in JavaScript using the typed LGTM SDK (`require("lgtm")`), with zero hardcoded workflow assumptions in the engine. `addCommand` runs a program when a step starts and hands its output to the step's agents; `addLaunchInstruction` tells the orchestrator how to launch an agent, printed with the launch as `launch-instructions` and kept out of the agent's brief.
- **Explicit outcomes and safe loops.** Every slot and gate declares its outcomes with meanings. `lgtm task report` validates every agent report against those outcomes, and `lgtm task advance` evaluates transition conditions and exact edge-counted `limit(n)` guards. Loops with no `limit` and no gate build and are marked with warnings in `lgtm check` and `lgtm workflow draw`.
- **Snapshot isolation with live environment settings.** Each task freezes its workflow modules and built graph at `lgtm task create` so edits on disk never disrupt running tasks, while `models`, `harnesses`, `limits`, `hooks`, and `allowed-programs` stay live.
- **You approve before code is written, where you want to.** On `supervised-task` the architecture reaches you before any code: the cause, the solutions with their price now and their upkeep, module boundaries, and security threats with checkable measures.
- **Dry-run and preflight before spending tokens.** `lgtm workflow walk` simulates any path through a workflow in memory without launching agents and lists the commands each brief asks for without running them, and `lgtm check` validates graphs, files, skills, command programs, prices, hooks, and subscription windows, and asks each harness whether it runs the models you gave it, before a run begins.
- **One concern per agent.** Narrow parallel slots (`task`, `tests` and `architecture` on every ticket, `qa`, `architect-check` and `security-check` on the whole) catch more defects than one general review pass.
- **State lives outside the context.** `lgtm` stores every task's step, briefs, reports, and history in SQLite, so context compaction loses nothing.
- **A run stops before your subscriptions run out.** `lgtm` reads harness subscription windows, warns the orchestrator near a limit, and holds launches on that harness until reset.
- **You see what a run cost.** Harness hooks record sessions. `lgtm report serve` serves a page that breaks time, tokens with cache, API-equivalent cost, and owner wait time down by task (with workflow and reason), role, model, harness, and session. `lgtm report show` prints a summary of the run or of one task as YAML, so a script, an agent, and an owner on a machine without a browser can read the numbers too.

Every decision and its basis: [PRINCIPLES.md](skills/setup-lgtm/PRINCIPLES.md).

## Requirements

- a directory to work in, and git when a workflow prepares branches and worktrees, as the reference workflow does;
- an agent harness that reads skills and can launch child agents;
- for the report: hooks and session journals of Claude Code, Codex, or Antigravity CLI;
- Linux, macOS, or Windows x64.

## Install

Each [release](https://github.com/hakastein/lgtm/releases) has an archive for Linux and macOS (amd64 and arm64) with the `lgtm` binary and the `skills/` directory (including the reference workflows and SDK declarations in `skills/setup-lgtm/workflows/`):

```bash
curl -fsSL https://github.com/hakastein/lgtm/releases/latest/download/lgtm_linux_amd64.tar.gz | tar xz -C ~/.local/bin lgtm
```

On Windows, `lgtm_windows_amd64.zip` holds `lgtm.exe`; put it in a directory on `PATH`:

```powershell
Invoke-WebRequest https://github.com/hakastein/lgtm/releases/latest/download/lgtm_windows_amd64.zip -OutFile lgtm.zip
Expand-Archive lgtm.zip "$env:LOCALAPPDATA\Programs\lgtm"
```

Copy the directories from the archive's `skills/` into a directory your harness reads skills from. When you update LGTM, replace the binary and the skill directories together so the skills and reference workflows match the binary.

With Go 1.26, `go install` builds the binary alone; copy `skills/` from a release archive or a checkout of this repository:

```bash
go install github.com/hakastein/lgtm/cmd/lgtm@latest
```

## Quick start

1. Invoke the `setup-lgtm` skill. It inspects your harnesses, skills, and repository, describes the process it proposes for each kind of work there, asks for the settings it could not find, writes the JavaScript workflows and YAML settings once you approve, configures `lgtm hook` in your chosen harnesses, starts the run with `lgtm run start`, and verifies everything with `lgtm check`.
2. Invoke the `lgtm` skill with your tasks.

The smallest working example that passes `lgtm check` (one minimal `lgtm.yaml` and one minimal `.lgtm/workflows/task.js`):

`lgtm.yaml`:

```yaml
skill-dirs: [~/.claude/skills]
models:
  default: [{model: sonnet, effort: high}]
prices: https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json
```

`.lgtm/workflows/task.js`:

```js
"use strict";

const { Workflow, Step, Gate, Role, file } = require("lgtm");

const architect = new Role("architect", (b) => b.addInstruction(file("roles/architect.md")));

exports.description = "Architecture and owner approval";

exports.workflow = () => {
  const wf = new Workflow("task");
  wf.setWorktree(".lgtm/worktrees/{id}");
  wf.addStep(
    "architecture",
    new Step(architect.slot().addOutcome("DONE", "the architecture is ready"))
  );
  wf.addStep(
    "approval",
    new Gate("Review the architecture and decide.")
      .addOutcome("APPROVED", "accept it")
      .addOutcome("CHANGES_REQUESTED", "revise it")
  );
  wf.addExit("done");
  wf.setStartStep("architecture");
  wf.addTransition("architecture", "approval", "DONE");
  wf.addTransition("approval", "done", "APPROVED");
  wf.addTransition("approval", "architecture", "CHANGES_REQUESTED");
  return wf;
};
```

## Workflows and settings

Workflows are JavaScript modules discovered from `<repo>/.lgtm/workflows/*.js` (repository workflows, winning on a name clash) and `~/.lgtm/workflows/*.js` (`%USERPROFILE%\.lgtm\workflows\*.js` on Windows, personal workflows). `lgtm run start` writes `<repo>/.lgtm/.gitignore` when it is missing, so `.lgtm/workflows/` is tracked while the run data next to it is not. Type declarations for `require("lgtm")` ship in [skills/setup-lgtm/workflows/lgtm.d.ts](skills/setup-lgtm/workflows/lgtm.d.ts).

YAML settings live in three files merged in order:

| File | Holds |
|---|---|
| `~/.lgtm/lgtm.yaml` (`%USERPROFILE%\.lgtm\lgtm.yaml` on Windows) | personal defaults across repositories: `skill-dirs`, `models`, `harnesses`, `soul`, `hooks`, `limits`, `prices`, `allowed-programs` |
| `<repo>/lgtm.yaml` | portable repository settings (`prices`, `soul`); in git |
| `<repo>/lgtm.local.yaml` | personal overrides for this repository (`models`, `harnesses`, `hooks`, `limits`, `skill-dirs`, `soul`, `allowed-programs`); out of git |

`allowed-programs` is accepted only in the personal settings file and an untracked `<repo>/lgtm.local.yaml`, so a cloned repository cannot authorize programs for the `addCommand` entries of its workflows.

Once `lgtm run start` has started the repository's run, `lgtm config set` stores run values (or task values with `--task <id>`) in the database, `lgtm task create --set` / `-f` sets initial task values, and `lgtm config unset` removes them.

Every key, path, and command contract: [SETTINGS.md](skills/setup-lgtm/SETTINGS.md).

## What's inside

**Skills**

| Skill | Does |
|---|---|
| [`lgtm`](skills/lgtm/SKILL.md) | how the orchestrator runs any workflow: interview, launches, owner gates |
| [`setup-lgtm`](skills/setup-lgtm/SKILL.md) | writes JavaScript workflows and lean YAML settings, installs hooks, runs `lgtm check` |
| [`domain-naming`](skills/domain-naming/SKILL.md) | role skill: established open-source engineering terminology over conversational phrasing |
| [`software-design`](skills/software-design/SKILL.md) | role skill: the principles by which code is designed, written and reviewed |
| [`test-design`](skills/test-design/SKILL.md) | role skill: rules as functions, and each behaviour tested once, at the level that owns it |

**Roles of the reference workflows**

Where a row names only `task`, `supervised-task` has the same step; it has `code-review`, your gate, in place of `merge` and `landing`, the gate for a target branch only you may merge into.

| Role | Workflow: steps / slots | Job |
|---|---|---|
| [`orchestrator`](skills/lgtm/roles/orchestrator.md) | every step and gate of every workflow | starts each role with the brief `lgtm` wrote; brings every question to the owner and the owner's words back. It is the agent you give the queue to, with the [`lgtm`](skills/lgtm/SKILL.md) skill; it designs, writes and judges nothing |
| [`architect`](skills/lgtm/roles/architect.md) | `task`: `architecture`, `architecture-review`; `acceptance`: `verify` (`architect-check`), `triage`, `fix-tasks` | [decides](skills/lgtm/tasks/architecture.md) which modules the change needs, what each one owns, and what each solution costs now and later; a second one [reviews that](skills/lgtm/tasks/architecture-review.md) before tests; checks the merged tickets against the parent item, [decides](skills/lgtm/tasks/triage.md) which findings of the whole are fixed and [writes them as tasks](skills/lgtm/tasks/fix-tasks.md) |
| `root-cause-analyst` | `task`: `root-cause`, `open-findings` | before any fix, [decides](skills/lgtm/tasks/root-cause.md) which findings of `review` and `qa` are real and what they come from: a mistake in code or tests, a wrong structure, or a decision only the owner may change; when the rounds of fixes run out, [lists](skills/lgtm/tasks/open-findings.md) what is left by severity |
| `security` | `supervised-task`: `architecture-review` (`security-assessment`), `review` (`security-check`); `acceptance`: `verify` (`security-check`) | [names threats](skills/lgtm/tasks/threat-assessment.md) and checkable measures before code, then [finds every measure](skills/lgtm/tasks/threat-check.md) in the diff |
| `git-ops` | `task`: `prepare`, `merge`, `cleanup`; `acceptance`: `prepare`, `cleanup` | [prepares](skills/lgtm/tasks/prepare.md) branches and worktrees, [records](skills/lgtm/tasks/baseline.md) which checks fail before the task, merges tickets and reverts a merge that breaks the target branch, and [cleans up](skills/lgtm/tasks/cleanup.md) after exits |
| [`test-writer`](skills/lgtm/roles/test-writer.md) | `task`: `tests` | [writes failing tests](skills/lgtm/tasks/tests.md) for the task's behaviour before production code |
| [`developer`](skills/lgtm/roles/developer.md) | `task`: `development`, `minor-fix` | [writes production code](skills/lgtm/tasks/development.md) until the tests pass, settles conflicts with the target branch, and applies [minor fixes](skills/lgtm/tasks/minor-fix.md) without helpers |
| [`writer`](skills/lgtm/roles/writer.md) | helper of `developer` | writes documentation, comments, and messages for people, true to the code |
| [`reviewer`](skills/lgtm/roles/reviewer.md) | `task`: `review` (`task`, `tests`, `architecture`) | judges the branch, one concern per launch: [the task](skills/lgtm/tasks/review-task.md), [the tests](skills/lgtm/tasks/review-tests.md), [the architecture](skills/lgtm/tasks/review-architecture.md) |
| [`qa`](skills/lgtm/roles/qa.md) | `task`: `qa`; `acceptance`: `verify` | [uses the result](skills/lgtm/tasks/qa.md) like its consumer and attaches evidence |
| `ci` | `task`: `ci`; `acceptance`: `ci`, for a parent item with a branch of its own | [pushes](skills/lgtm/tasks/ci.md) commits, manages the pull request, checks for target-branch conflicts, and reports CI results |

A role without a file of its own is its tasks. The skill keeps them apart: `roles/` says what an agent answers for, `tasks/` what it does in one slot, `templates/` holds the shape of findings. `lgtm` puts them together into the brief of each launch.

**The `lgtm` command**

| Command | Does |
|---|---|
| `lgtm run start` | starts (or keeps) the repository's run, writes `.lgtm/.gitignore` when it is missing, and prints the run directory as YAML |
| `lgtm workflow list` | lists discovered workflows as YAML |
| `lgtm workflow draw [<name> \| --task <id>] [--format html\|svg] [--theme dark\|light]` | prints a workflow drawn as nested state machines: an interactive HTML page (the default) or an animated SVG picture; with `--task`, the task's snapshotted graph with its current step and the used part of every limit |
| `lgtm workflow show [<name> \| --task <id>]` | prints a workflow's built graph (and with `--task`, current step and counts) as YAML |
| `lgtm workflow walk <name> [step-outcome]…` | walks a workflow in memory by given outcomes without launching agents; lists the commands of each brief and runs none |
| `lgtm check [workflow]` | validates workflows and settings, warns on unlimited loops, probes briefs and checks each command's program against `allowed-programs` and `PATH` without running it, asks each harness, without a prompt, whether it runs the models and efforts set for its slots and helpers, and verifies prices, hooks, and limits |
| `lgtm config [--task <id>]` | prints merged settings as YAML with a header comment listing the loaded layers in merge order, or per-layer validation problems |
| `lgtm config set [--task <id>] <key>=<value>… [-f file]…` | stores run values, or task values with `--task <id>`; `<key>=null` hides lower layers |
| `lgtm config unset [--task <id>] <key>… \| --all` | removes stored keys from run or task values so lower layers show again |
| `lgtm limits [--task <id>]` | prints every subscription window of the harnesses in `limits` against its limit (`ok`, `NEAR`, `STOP`, or `--` with no limit set) |
| `lgtm task create <id> --workflow <name> --reason <text> [--blocked-by <id>]… [--set key=value]… [-f file]…` | snapshots `<name>`, enters its start step (or creates it unstarted when `--blocked-by` is given), and prints the task as YAML |
| `lgtm task block <id> --blocked-by <id>…` | adds blockers to a task that has not started yet and prints it as YAML |
| `lgtm task show <id>` | prints a task's current step, how to start each launch with live models/limits, and launch statuses as YAML |
| `lgtm task list` | prints every task of the run as YAML |
| `lgtm task report <id> <slot> <outcome> --file <path> [--model <model>] [--attach <file>]… [--reason <text>] [--workflow <name>]` | validates and records a launch's outcome and answer file (plus optional attachments) |
| `lgtm task relaunch <id> <slot> [--model <model>]` | supersedes a launch's report, opens the next attempt and writes its brief |
| `lgtm task advance <id> [event] [--workflow <name>]` | starts a blocked task once every blocker has reached an exit (no event), or advances an agent step (no event) or a gate (the owner's decision as `<event>`), switches the step and then runs its commands (a refused program or a missing model leaves the task unchanged; a command that could not run is listed under `unfinished-commands`), and prints the task as YAML |
| `lgtm task move <id> <step> --reason <text> [--confirm <code>]` | puts a task that stands on the wrong step on another step of its workflow, forward or back, past its transitions and gates; the first call changes nothing and prints the code that confirms the move. The ordinary way on is `lgtm task advance` |
| `lgtm task delete <id>` | deletes an untouched task (unstarted, or still at its start step) that blocks no other task, its task values, and `.lgtm/tasks/<id>/` |
| `lgtm hook <driver>` | records a harness hook event from stdin (`claude`, `codex`, `antigravity`) and, on a prompt of the orchestrator, prints near-limit warnings and a reminder of its role; invoked by harnesses |
| `lgtm report show [--task <id>]` | ingests session journals and prints a summary of time, tokens, and cost as YAML: the run by task, role, model, and step, or with `--task` one task by role and step |
| `lgtm report serve [--open]` | ingests session journals, prints the address of the HTML report of time, tokens, cache, cost, and owner waiting, and serves it until stopped; `--open` opens it in a browser |

A command either reads or changes LGTM domain state, never both; [SETTINGS.md](skills/setup-lgtm/SETTINGS.md) lists which is which.

`lgtm` keeps runs in `~/.local/share/lgtm/lgtm.db` (`%LocalAppData%\lgtm\lgtm.db` on Windows); every platform path is in [SETTINGS.md](skills/setup-lgtm/SETTINGS.md). It reads session journals of Claude Code, Codex, and Antigravity CLI through [smith](https://github.com/hakastein/smith); prices come from LiteLLM.

## Development

```bash
go vet ./... && go test ./...
```

[AGENTS.md](AGENTS.md) says where a change goes and what changes together.
