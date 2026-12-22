# LGTM

A development workflow engine that agents run and you control. LGTM is the configuration and visualisation of the software development life cycle: every stage is a step of a JavaScript workflow built on the LGTM SDK, and `lgtm` loads it, checks it, runs tasks on it, and draws it.

You hand over a queue of tasks. An orchestrator discovers the repository's workflows, creates each task on the workflow that fits, and drives it through design, design review, your approval, worktree preparation, TDD tests, development, parallel review passes, QA, CI, landing, and cleanup. Each workflow is a JavaScript module using `require("lgtm")` that says only what the process is, while the model and harness of every role, limits, hooks, and allowed programs live in lean YAML settings. `lgtm` snapshots every task's workflow at creation, validates declared outcomes on every report, enforces transition order and loop limits, runs the programs a step lists when a task enters it, and checks your setup before a run starts.

The reference workflow in [skills/setup-lgtm/workflows/task.js](skills/setup-lgtm/workflows/task.js) (with shared roles in [skills/setup-lgtm/workflows/roles.js](skills/setup-lgtm/workflows/roles.js)), drawn by `lgtm workflow draw task`:

```mermaid
flowchart LR
  start(( )) ==> s0
  subgraph s0 ["plan"]
    direction LR
    s1["design<br/><small>architect</small>"]
    s2["design-review<br/><small>lead, security-assessment (security)</small>"]
    s3{{"approval<br/><small>gate</small>"}}
    s4["prepare<br/><small>git-ops</small>"]
    s5(("approved"))
    s6(("rejected"))
    s7(("rerouted"))
    s1 -->|"DONE"| s2
    s1 -->|"rerouted"| s7
    s2 -->|"DONE"| s3
    s3 -->|"APPROVED"| s4
    s1 <---|"CHANGES_REQUESTED"| s3
    s3 -->|"REJECTED"| s6
    s3 -->|"rerouted"| s7
    s4 -->|"DONE"| s5
  end
  subgraph s8 ["build"]
    direction LR
    s9["tests<br/><small>test-writer</small>"]
    s10["development<br/><small>developer</small>"]
    s11["review<br/><small>task (reviewer), tests (reviewer), security-check (security), architect-check (architect)</small>"]
    s12["review-triage<br/><small>architect</small>"]
    s13{{"review-gate<br/><small>gate</small>"}}
    s14(("reviewed"))
    s15(("redesign"))
    s16(("rejected"))
    s17(("abandoned"))
    s18(("rerouted"))
    s9 -->|"DONE"| s10
    s9 -->|"DESIGN_DOES_NOT_FIT"| s13
    s10 -->|"DONE"| s11
    s10 -->|"DESIGN_DOES_NOT_FIT"| s13
    s11 -->|"PASS"| s14
    s11 -->|"NEEDS_FIX"| s12
    s10 <-.-|"FIX ≤ 3"| s12
    s12 -->|"FIX"| s13
    s9 <-.-|"FIX_TESTS ≤ 3"| s12
    s12 -->|"FIX_TESTS"| s13
    s12 -->|"REDESIGN"| s13
    s13 -->|"PASS"| s14
    s10 <---|"NEEDS_FIX"| s13
    s9 <---|"FIX_TESTS"| s13
    s13 -->|"REDESIGN"| s15
    s13 -->|"REJECTED"| s16
    s13 -->|"ABANDONED"| s17
    s13 -->|"rerouted"| s18
  end
  subgraph s19 ["verify"]
    direction LR
    s20["qa<br/><small>qa</small>"]
    s21["qa-triage<br/><small>architect</small>"]
    s22{{"qa-gate<br/><small>gate</small>"}}
    s23(("verified"))
    s24(("failed"))
    s25(("redesign"))
    s26(("abandoned"))
    s20 -->|"PASS"| s23
    s20 -->|"FAIL"| s21
    s21 -->|"PASS"| s23
    s21 -.->|"NEEDS_FIX ≤ 3"| s24
    s21 -->|"NEEDS_FIX"| s22
    s21 -->|"NEEDS_DECISION"| s22
    s22 -->|"PASS"| s23
    s22 -->|"NEEDS_FIX"| s24
    s22 -->|"REDESIGN"| s25
    s22 -->|"ABANDONED"| s26
  end
  subgraph s27 ["release"]
    direction LR
    s28["ci<br/><small>ci</small>"]
    s29{{"landing<br/><small>gate</small>"}}
    s30["minor-fix<br/><small>developer</small>"]
    s31["resolve-conflicts<br/><small>developer</small>"]
    s32(("landed"))
    s33(("resolved"))
    s34(("failed"))
    s35(("redesign"))
    s36(("abandoned"))
    s28 -->|"PASS"| s29
    s28 -.->|"FAIL ≤ 3"| s34
    s28 -->|"FAIL"| s29
    s28 -.->|"MINOR_FIX ≤ 2"| s30
    s28 -->|"MINOR_FIX"| s29
    s28 -.->|"CONFLICT ≤ 3"| s31
    s28 -->|"CONFLICT"| s29
    s29 -->|"LANDED"| s32
    s29 -->|"MINOR_FIX"| s30
    s29 -->|"CONFLICT"| s31
    s29 -->|"NEEDS_FIX"| s34
    s29 -->|"REDESIGN"| s35
    s29 -->|"ABANDONED"| s36
    s28 <---|"DONE"| s30
    s30 -->|"NEEDS_FIX"| s34
    s31 -->|"DONE"| s33
  end
  s37["cleanup<br/><small>git-ops</small>"]
  s38["cleanup-rejected<br/><small>git-ops</small>"]
  s39["cleanup-abandoned<br/><small>git-ops</small>"]
  s40(["done"])
  s41(["rejected"])
  s42(["abandoned"])
  s43(["rerouted"])
  s0 -->|"approved"| s8
  s0 -->|"rejected"| s38
  s0 -->|"rerouted"| s43
  s8 -->|"reviewed"| s19
  s0 <---|"redesign"| s8
  s8 -->|"rejected"| s38
  s8 -->|"abandoned"| s39
  s8 -->|"rerouted"| s43
  s19 -->|"verified"| s27
  s8 <---|"failed"| s19
  s0 <---|"redesign"| s19
  s19 -->|"abandoned"| s39
  s27 -->|"landed"| s37
  s8 <---|"resolved"| s27
  s8 <---|"failed"| s27
  s0 <---|"redesign"| s27
  s27 -->|"abandoned"| s39
  s37 -->|"DONE"| s40
  s38 -->|"DONE"| s41
  s39 -->|"DONE"| s42
  classDef gate fill:#fff4d6,stroke:#d28e05
  classDef final fill:#eee,stroke:#888,color:#555
  class s3,s13,s22,s29 gate
  class s5,s6,s7,s14,s15,s16,s17,s18,s23,s24,s25,s26,s32,s33,s34,s35,s36,s40,s41,s42,s43 final
  %% review-triage --FIX--> development ≤ 3
  %% review-triage --FIX_TESTS--> tests ≤ 3
  %% qa-triage --NEEDS_FIX--> verify/failed ≤ 3
  %% ci --FAIL--> release/failed ≤ 3
  %% ci --MINOR_FIX--> minor-fix ≤ 2
  %% ci --CONFLICT--> resolve-conflicts ≤ 3
```

A minor fix found by CI or on the pull request goes to `developer` at `minor-fix` (without helpers) and back to `ci`; everything larger goes back through `build`. When the branch conflicts with the target branch, `developer` resolves conflicts at `resolve-conflicts` and the task passes tests, development, review, QA, and CI again. A task that belongs on another workflow exits through `rerouted` with its collected answers as material for the new task.

## Why

- **Your process in real code.** Define steps, roles, dynamic briefs, multi-role outcome predicates, and runtime task guards in JavaScript using the typed LGTM SDK (`require("lgtm")`), with zero hardcoded workflow assumptions in the engine. `addCommand` runs a program when a step starts and hands its output to the step's agents; `addLaunchInstruction` tells the orchestrator how to launch an agent, printed with the launch as `launch-instructions` and kept out of the agent's brief.
- **Explicit outcomes and safe loops.** Every slot and gate declares its outcomes with meanings. `lgtm task report` validates every agent report against those outcomes, and `lgtm task advance` evaluates transition conditions and exact edge-counted `limit(n)` guards. Loops with no `limit` and no gate build and are marked with warnings in `lgtm check` and `lgtm workflow draw`.
- **Snapshot isolation with live environment settings.** Each task freezes its workflow modules and built graph at `lgtm task create` so edits on disk never disrupt running tasks, while `models`, `harnesses`, `limits`, `hooks`, and `allowed-programs` stay live.
- **You approve before code is written.** Every design reaches you once, whole: the cause, module boundaries, what a lead thinks is excess, and security threats with checkable measures.
- **Dry-run and preflight before spending tokens.** `lgtm workflow walk` simulates any path through a workflow in memory without launching agents and lists the commands each brief asks for without running them, and `lgtm check` validates graphs, files, skills, models, command programs, prices, hooks, and subscription windows before a run begins.
- **One concern per agent.** Narrow parallel slots (`task`, `tests`, `security-check`, `architect-check`) catch more defects than one general review pass.
- **State lives outside the context.** `lgtm` stores every task's step, briefs, reports, and history in SQLite, so context compaction loses nothing.
- **A run stops before your subscriptions run out.** `lgtm` reads harness subscription windows, warns the orchestrator near a limit, and holds launches on that harness until reset.
- **You see what a run cost.** Harness hooks record sessions; `lgtm report` aggregates time, tokens with cache, API-equivalent cost, and owner wait time by task (with workflow and reason), role, model, harness, and session.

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

1. Invoke the `setup-lgtm` skill. It inspects your harnesses, skills, and repository, proposes JavaScript workflows and YAML settings, writes them once you approve, configures `lgtm hook` in your chosen harnesses, starts the run with `lgtm run start`, and verifies everything with `lgtm check`.
2. Invoke the `lgtm` skill with your tasks.

The smallest working example that passes `lgtm check` (one minimal `lgtm.yaml` and one minimal `.lgtm/workflows/task.js`):

`lgtm.yaml`:

```yaml
skill-dirs: [~/.claude/skills]
models:
  default: [sonnet high]
prices: https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json
```

`.lgtm/workflows/task.js`:

```js
"use strict";

const { Workflow, Step, Gate, Role, file } = require("lgtm");

const architect = new Role("architect", (b) => b.addInstruction(file("architect.md")));

exports.description = "Design and owner approval";

exports.workflow = () => {
  const wf = new Workflow("task");
  wf.setWorktree(".lgtm/worktrees/{id}");
  wf.addStep(
    "design",
    new Step(architect.slot().addOutcome("DONE", "design is ready"))
  );
  wf.addStep(
    "approval",
    new Gate("Review the design and decide.")
      .addOutcome("APPROVED", "accept design")
      .addOutcome("CHANGES_REQUESTED", "revise design")
  );
  wf.addExit("done");
  wf.setStartStep("design");
  wf.addTransition("design", "approval", "DONE");
  wf.addTransition("approval", "done", "APPROVED");
  wf.addTransition("approval", "design", "CHANGES_REQUESTED");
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
| [`lgtm`](skills/lgtm/SKILL.md) | the orchestrator: universal workflow principles, interview, briefs, owner gates |
| [`setup-lgtm`](skills/setup-lgtm/SKILL.md) | writes JavaScript workflows and lean YAML settings, installs hooks, runs `lgtm check` |
| [`domain-naming`](skills/domain-naming/SKILL.md) | role skill: established open-source engineering terminology over conversational phrasing |

**Roles of the reference `task` workflow**

| Role | Steps / slots | Job |
|---|---|---|
| [`architect`](skills/lgtm/architect.md) | `design`, `review` (`architect-check`), `review-triage`, `qa-triage` | designs the ideal change (cause, domain model, solution, traps, QA scenarios); checks the diff against the design; triages review findings ([review-triage.md](skills/lgtm/review-triage.md)) and QA findings ([qa-triage.md](skills/lgtm/qa-triage.md)) |
| [`lead`](skills/lgtm/lead.md) | `design-review` | weighs the design: excess, module boundaries, smallest variant and its cost, what must stay |
| [`security`](skills/lgtm/security.md) | `design-review` (`security-assessment`), `review` (`security-check`) | identifies threats and checkable measures before code, then verifies every measure in the diff |
| [`git-ops`](skills/lgtm/prepare.md) | `prepare`, `cleanup`, `cleanup-rejected`, `cleanup-abandoned` | prepares the task branch and worktree ([prepare.md](skills/lgtm/prepare.md)) and cleans up worktrees and landed branches after exits ([cleanup.md](skills/lgtm/cleanup.md)) |
| [`test-writer`](skills/lgtm/test-writer.md) | `tests` | writes failing tests for the design's behaviours before production code |
| [`developer`](skills/lgtm/developer.md) | `development`, `minor-fix`, `resolve-conflicts` | implements production code until tests pass; applies minor fixes ([minor-fix.md](skills/lgtm/minor-fix.md)) without helpers; merges the target branch and resolves conflicts |
| [`writer`](skills/lgtm/writer.md) | helper of `developer` | writes documentation, comments, and messages for people, true to the code |
| [`reviewer`](skills/lgtm/reviewer.md) | `review` (`task`, `tests`) | judges whether the diff meets the task requirements (`task`) and whether tests check behaviour and respect test ownership (`tests`) |
| [`qa`](skills/lgtm/qa.md) | `qa` | exercises the built result like its consumer and attaches evidence |
| [`ci`](skills/lgtm/ci.md) | `ci` | pushes commits, manages the pull request, checks for target-branch conflicts, and reports CI results |

**The `lgtm` command**

| Command | Does |
|---|---|
| `lgtm run start` | starts (or keeps) the repository's run, writes `.lgtm/.gitignore` when it is missing, and prints the run directory as YAML |
| `lgtm workflow list` | lists discovered workflows as YAML |
| `lgtm workflow draw [<name> \| --task <id>]` | draws a workflow (or a task's snapshotted graph with current step and loop counts) as a Mermaid flowchart |
| `lgtm workflow show [<name> \| --task <id>]` | prints a workflow's built graph (and with `--task`, current step and counts) as YAML |
| `lgtm workflow walk <name> [step-outcome]…` | walks a workflow in memory by given outcomes without launching agents; lists the commands of each brief and runs none |
| `lgtm check [workflow]` | validates workflows and settings, warns on unlimited loops, probes briefs and checks each command's program against `allowed-programs` and `PATH` without running it, and verifies prices, hooks, and limits |
| `lgtm config [--task <id>]` | prints merged settings and `sources` as YAML, or per-layer validation problems |
| `lgtm config set [--task <id>] <key>=<value>… [-f file]…` | stores run values, or task values with `--task <id>`; `<key>=null` hides lower layers |
| `lgtm config unset [--task <id>] <key>… \| --all` | removes stored keys from run or task values so lower layers show again |
| `lgtm limits [--task <id>]` | prints configured subscription windows against their limits (`ok`, `NEAR`, `STOP`) |
| `lgtm task create <id> --workflow <name> --reason <text> [--set key=value]… [-f file]…` | snapshots `<name>`, enters its start step, and prints the initial step as YAML |
| `lgtm task show <id>` | prints a task's current step, stored briefs, live models/limits, and launch statuses as YAML |
| `lgtm task list` | prints every task of the run as YAML |
| `lgtm task report <id> <slot> <outcome> --file <path> [--model <model>] [--attach <file>]… [--reason <text>] [--workflow <name>]` | validates and records a launch's outcome and answer file (plus optional attachments) |
| `lgtm task relaunch <id> <slot> [--model <model>]` | supersedes a launch's report and opens the next attempt with new brief and answer paths |
| `lgtm task advance <id> [event] [--workflow <name>]` | advances an agent step (no event) or a gate (the owner's decision as `<event>`), runs the commands of the entered step (a refused program leaves the task on its step), and prints the next step as YAML |
| `lgtm task delete <id>` | deletes an untouched task (still at its start step), its task values, and `.lgtm/tasks/<id>/` |
| `lgtm hook <driver>` | records a harness hook event from stdin (`claude`, `codex`, `antigravity`); invoked by harnesses |
| `lgtm report [--open]` | ingests session journals and serves the HTML report of time, tokens, cache, cost, and owner waiting |

A command either reads or changes LGTM domain state, never both; [SETTINGS.md](skills/setup-lgtm/SETTINGS.md) lists which is which.

`lgtm` keeps runs in `~/.local/share/lgtm/lgtm.db` (`%LocalAppData%\lgtm\lgtm.db` on Windows); every platform path is in [SETTINGS.md](skills/setup-lgtm/SETTINGS.md). It reads session journals of Claude Code, Codex, and Antigravity CLI through [smith](https://github.com/hakastein/smith); prices come from LiteLLM.

## Development

```bash
go vet ./... && go test ./...
```

[AGENTS.md](AGENTS.md) says where a change goes and what changes together.
