# LGTM

A development pipeline that agents run and you control. LGTM is the configuration and visualisation of the software development life cycle: every stage is a step of a workflow in your settings, and `lgtm` prints it, enforces it and draws it.

You hand over a queue of tasks. An orchestrator takes each one through design, design review, your approval, preparation of its branch, tests, development, review, QA, CI and landing, launching a fresh agent for every role. Which steps there are, which roles work at each, on which models, with which tools and skills — that is your settings file. `lgtm` holds every task to the steps, the transitions and their limits, and runs the checks before a run, so they hold on the tenth task the same as on the first.

The reference workflow in [lgtm.yaml](lgtm.yaml) (`skills/setup-lgtm/lgtm.yaml` in a release archive), drawn by `lgtm pipeline`:

```mermaid
flowchart LR
  start(( )) ==> s1
  subgraph s1 ["plan"]
    direction LR
    s0["design<br/><small>architect</small>"]
    s2["design-review<br/><small>lead, security-assessment</small>"]
    s3{{"approval<br/><small>owner</small>"}}
    s4(["prepare<br/><small>orchestrator</small>"])
    s25(("approved"))
    e0(["rejected"])
    s0 ==>|"DONE"| s2
    s2 ==>|"DONE"| s3
    s3 ==>|"APPROVED"| s4
    s0 <---|"CHANGES_REQUESTED"| s3
    s3 -->|"REJECTED"| e0
    s4 ==>|"DONE"| s25
  end
  subgraph s5 ["build"]
    direction LR
    s6["tests<br/><small>test-writer</small>"]
    s7["development<br/><small>developer</small>"]
    s8["review<br/><small>reviewer-task, reviewer-tests, security-check, architect-check</small>"]
    s15{{"review-gate<br/><small>owner</small>"}}
    s17["review-triage<br/><small>architect</small>"]
    s22(("redesign"))
    s24(("reviewed"))
    e3(["abandoned"])
    e4(["rejected"])
    s6 -->|"DESIGN_DOES_NOT_FIT"| s15
    s6 ==>|"DONE"| s7
    s7 -->|"DESIGN_DOES_NOT_FIT"| s15
    s7 ==>|"DONE"| s8
    s8 -->|"NEEDS_FIX"| s17
    s8 ==>|"PASS"| s24
    s15 -->|"ABANDONED"| e3
    s6 <---|"FIX_TESTS"| s15
    s7 <---|"NEEDS_FIX"| s15
    s15 -->|"PASS"| s24
    s15 -->|"REDESIGN"| s22
    s15 -->|"REJECTED"| e4
    s7 <-.-|"FIX ≤ 3"| s17
    s15 <---|"FIX > 3"| s17
    s6 <-.-|"FIX_TESTS ≤ 3"| s17
    s15 <---|"FIX_TESTS > 3"| s17
    s15 <---|"REDESIGN"| s17
  end
  subgraph s10 ["verify"]
    direction LR
    s9["qa<br/><small>qa</small>"]
    s16{{"qa-gate<br/><small>owner</small>"}}
    s32(("failed"))
    s33(("verified"))
    e5(["abandoned"])
    s9 -.->|"FAIL ≤ 3"| s32
    s9 -->|"FAIL > 3"| s16
    s9 ==>|"PASS"| s33
    s16 -->|"ABANDONED"| e5
    s16 -->|"NEEDS_FIX"| s32
    s16 -->|"PASS"| s33
  end
  subgraph s12 ["release"]
    direction LR
    s11(["ci<br/><small>orchestrator</small>"])
    s13{{"landing<br/><small>owner</small>"}}
    s18["minor-fix<br/><small>developer</small>"]
    s28(("failed"))
    s30(("redesign"))
    e1(["abandoned"])
    e2(["done"])
    s11 -.->|"FAIL ≤ 3"| s28
    s11 -->|"FAIL > 3"| s13
    s11 -.->|"MINOR_FIX ≤ 2"| s18
    s11 -->|"MINOR_FIX > 2"| s13
    s11 ==>|"PASS"| s13
    s13 -->|"ABANDONED"| e1
    s13 ==>|"LANDED"| e2
    s13 -->|"MINOR_FIX"| s18
    s13 -->|"NEEDS_FIX"| s28
    s13 -->|"REDESIGN"| s30
    s11 <---|"DONE"| s18
    s18 -->|"NEEDS_FIX"| s28
  end
  s1 ==>|"approved"| s5
  s1 <---|"redesign"| s5
  s5 ==>|"reviewed"| s10
  s5 <---|"failed"| s10
  s10 ==>|"verified"| s12
  s5 <---|"failed"| s12
  s1 <---|"redesign"| s12
  classDef owner fill:#fff4d6,stroke:#d28e05
  classDef final fill:#eee,stroke:#888,color:#555
  class s3,s15,s16,s13 owner
  class s25,e0,s22,s24,e3,e4,s32,s33,e5,s28,s30,e1,e2 final
  %% qa FAIL → failed ≤ 3 caps 5 loops through tests, review-gate, development, qa, review, review-triage
  %% ci FAIL → failed ≤ 3 caps 10 loops through tests, review-gate, development, qa, review, qa-gate, ci, review-triage
  %% ci MINOR_FIX → minor-fix ≤ 2 caps 11 loops through tests, review-gate, development, qa, review, qa-gate, ci, review-triage, minor-fix
  %% review-triage FIX → development ≤ 3 caps the loop development → review → review-triage → development
  %% review-triage FIX_TESTS → tests ≤ 3 caps 2 loops through tests, review-gate, development, review, review-triage
```

A minor fix found by CI or on the pull request goes to the developer and back to CI, and everything larger goes the whole way.

## Why

- **Your process, not ours.** One subscription or five, one harness or several, a review tool of your own in place of a reviewer agent: the pipeline is a state machine in your settings.
- **No endless loops, and no stop you did not ask for.** A loop goes round by itself only up to its limit, then the task stops for you: above, review sends the work back to the tests or to development, up to three times each, then you decide at `review-gate` — more rounds, a new design, or the end of the task. Your decision starts the limits anew. `lgtm` refuses a pipeline with a loop that passes neither a limit nor you.
- **You approve before code is written.** Every design reaches you once, whole: each decision with its reason, what a second agent thinks is excess, the threats and the measures against them.
- **A missing tool stops the run.** An agent left without the tool you require does the work "the way it can" and reports success. `lgtm check` finds it before the first task.
- **One concern per agent.** A reviewer that looks only at whether the task is done, another only at the tests, another only at security. Narrow passes find more than one general review.
- **The step lives outside the context.** `lgtm` keeps where every task stands, so context compaction loses nothing.
- **A run stops before your subscriptions run out.** `lgtm` reads the windows of each harness's subscription; the orchestrator hears of a window nearing your limit, and at the limit the roles on that harness wait for it to reset.
- **You see what a run cost.** Hooks in your harnesses name every session; `lgtm report` reads their journals and adds up time, tokens with cache, and cost at API prices by task, role and model, next to the time each task waited for you.

Every decision and what it rests on: [PRINCIPLES.md](skills/setup-lgtm/PRINCIPLES.md).

## Requirements

- a directory to work in; tests, development, review, QA, CI and landing need it to be a git repository and git 2.31 or later;
- an agent harness that reads skills and can launch child agents;
- the `ponytail` skill installed in `skill-dirs` (used by the `architect` role of the reference workflow);
- for the report: hooks and session journals of Claude Code, Codex or Antigravity CLI;
- Linux, macOS or Windows x64.

## Install

Each [release](https://github.com/hakastein/lgtm/releases) has an archive for Linux and macOS, amd64 and arm64, with the `lgtm` binary and the skills (including the reference `lgtm.yaml` in `skills/setup-lgtm`):

```bash
curl -fsSL https://github.com/hakastein/lgtm/releases/latest/download/lgtm_linux_amd64.tar.gz | tar xz -C ~/.local/bin lgtm
```

On Windows, `lgtm_windows_amd64.zip` holds `lgtm.exe`; put it in a directory on `PATH`:

```powershell
Invoke-WebRequest https://github.com/hakastein/lgtm/releases/latest/download/lgtm_windows_amd64.zip -OutFile lgtm.zip
Expand-Archive lgtm.zip "$env:LOCALAPPDATA\Programs\lgtm"
```

Put the directories from the archive's `skills/` where your harness reads skills. When you update LGTM, replace the binary and the skill directories together so the skills and the reference `lgtm.yaml` match the binary.

With Go 1.26, `go install` builds the binary alone; copy the skill directories from a release archive, or from a checkout of the repository together with its root `lgtm.yaml` into `setup-lgtm/`:

```bash
go install github.com/hakastein/lgtm/cmd/lgtm@latest
```

## Quick start

1. Invoke the `setup-lgtm` skill. It tells you what it will look through and change, looks at what you have, proposes the pipeline for this repository, writes your settings once you accept, adds the `lgtm hook` hooks to the harnesses you choose, starts the run with `lgtm run start` and runs `lgtm check`.
2. Invoke the `lgtm` skill with your tasks.

The smallest settings file that starts a run:

```yaml
skill-dirs: [~/.claude/skills]
models: [sonnet high]
worktree: .lgtm/worktrees/{id}
prices: https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json

roles:
  architect: {file: architect.md}

pipeline:
  initial: design
  states:
    design: {meta: {roles: [architect]}, on: {DONE: approval}}
    approval: {meta: {by: owner}, on: {APPROVED: done, CHANGES_REQUESTED: design}}
    done: {type: final}
```

## Settings

Three files, each a patch over the one before it:

| File | Holds |
|---|---|
| `~/.config/lgtm/lgtm.yaml`, `%AppData%\lgtm\lgtm.yaml` on Windows | what you use in every repository: models, hooks, limits, your skills and tools |
| `<repo>/lgtm.yaml` | what works on any machine with LGTM installed and what the repository's development needs; in git |
| `<repo>/lgtm.local.yaml` | what you use in this repository only; out of git |

Once `lgtm run start` has started the run of the repository, `lgtm config set` takes the same settings on the command line, `limits.claude.seven_day=80` or `-f fast-lane.yaml`, and keeps them as run values; `lgtm task create <id> --set …` keeps them as the task's values. `lgtm config unset <key>` removes a stored key again.

A local file over the repository's `lgtm.yaml` sets your models, skills, tools, limits and role overrides while the repository's file gives `pipeline`, `worktree`, `prices` and the roles it seats:

```yaml
skill-dirs: [~/.claude/skills, .claude/skills]
models: [sonnet high]

orchestrator:
  skills: [leading-our-runs]            # how you want a run led, as a skill of yours
  soul: ~/.config/lgtm/SOUL.md          # how the orchestrator speaks with you

roles:
  architect:
    models: [opus high]
  security-check:
    models: [opus high, sonnet high]    # one run on each
  reviewer-task:
    command: codex exec "Follow the brief at {brief}"   # a role can be a command
    harness: codex                      # whose subscription it spends
  reviewer-comments:                    # a role of your own
    file: docs/agents/reviewing-comments.md

limits:
  claude: {five_hour: 90, seven_day: 95}  # percent of a window at which its roles stop

tools:
  gh:
    for: [all]                          # mandatory for every agent role
    purpose: the task tracker and pull requests
    check: gh auth status
```

A pipeline goes into a file whole, under `pipeline`: in your personal file for every repository, or in a repository's file for that one. The reference [lgtm.yaml](lgtm.yaml) (`skills/setup-lgtm/lgtm.yaml` in a release archive) holds a complete workflow with its roles, `worktree` and `prices`.

Every key: [SETTINGS.md](skills/setup-lgtm/SETTINGS.md).

To share a setup, commit `lgtm.yaml` to the repository, or hand someone your file: `setup-lgtm` takes any settings file as a starting point.

## What's inside

**Skills**

| Skill | Does |
|---|---|
| [`lgtm`](skills/lgtm/SKILL.md) | the orchestrator: universal workflow principles, interview, briefs, owner gates |
| [`setup-lgtm`](skills/setup-lgtm/SKILL.md) | explains the pipeline and writes your settings |
| [`domain-naming`](skills/domain-naming/SKILL.md) | role skill: established open-source engineering terminology over conversational chat phrasing |

**Roles of the `lgtm` skill**

| Role | Step | Job |
|---|---|---|
| [`architect`](skills/lgtm/architect.md) | design, review-triage | the ideal change for the task: cause, domain model, solution, traps, QA scenarios; at `review-triage`, judges findings across rounds using [review-triage.md](skills/lgtm/review-triage.md) |
| [`lead`](skills/lgtm/lead.md) | design-review | weighs the design: what is excess, the smallest variant and its price, what must stay |
| [`security-assessment`](skills/lgtm/security.md) | design-review | threats the change opens and the measures the code must contain |
| [`test-writer`](skills/lgtm/test-writer.md) | tests | failing tests of the task's behaviour, from the design, before its code |
| [`developer`](skills/lgtm/developer.md) | development, minor-fix | production code until the test writer's tests pass; at `minor-fix`, makes a minor fix found at CI or on the pull request using [minor-fix.md](skills/lgtm/minor-fix.md) |
| [`writer`](skills/lgtm/writer.md) | the developer's helper | the documents, comments and messages for people the developer asks for, true to the code and in the form of their genre |
| [`reviewer-task`](skills/lgtm/reviewer.md) | review | does the diff do what the task asks, and nothing beyond |
| [`reviewer-tests`](skills/lgtm/reviewer.md) | review | do the tests check the task's behaviour, and did only a test writer change them |
| [`security-check`](skills/lgtm/security.md) | review | are the measures in the diff |
| [`architect-check`](skills/lgtm/architect.md) | review | does the diff follow the design, module boundaries and the repository's rules |
| [`qa`](skills/lgtm/qa.md) | qa | uses the result the way its consumer will |

**The `lgtm` command**

| Command | Does |
|---|---|
| `lgtm run start` | starts the run of the repository and prints its directory; until then `lgtm hook` records nothing and the other commands that change state refuse |
| `lgtm check` | tells whether the pipeline can start: role and step files, skills, the orchestrator's soul when set, command roles' programs, tool checks, the price list, hook events of the harnesses in `hooks`, and the subscription windows `limits` names |
| `lgtm config` | prints the merged settings and where each comes from, or what is wrong with them; `--task <id>` with the task's values |
| `lgtm config set <key>=<value>… [-f file]…` | stores run values, or task values with `--task <id>`; `<key>=null` hides the key of the layers below |
| `lgtm config unset <key>…` | removes stored keys from the run values, or the task values with `--task <id>`, so the layer below shows; `--all` removes the whole layer |
| `lgtm limits` | prints the subscription windows `limits` names against their limits |
| `lgtm pipeline` | draws the pipeline as a Mermaid flowchart with its groups, loops and limits; `--task <id>` with the task's step and how often it took each limited transition |
| `lgtm task create <id>` | creates a task at the pipeline's first step and prints it at that step as YAML; `--set` and `-f` give the task's values; refuses an existing or invalid ID |
| `lgtm task show <id>` | prints the step a task stands at, in the same form |
| `lgtm task advance <id> <event>` | moves a task by the event its step ended with: `DONE`, `PASS`, `NEEDS_FIX` and the others of the step; refuses `PASS` on a commit other than the one the nearest earlier step on the branch verified |
| `lgtm task list` | prints every task of the run as YAML |
| `lgtm task delete <id>` | deletes a task that still stands at the step it was created at, with no outcome, together with its task values and its files under `.lgtm/tasks/<id>/` |
| `lgtm task write <id> <role> [--model <model>] [--attach <file>]…` | writes a role's answer from stdin to `.lgtm/tasks/<id>/<step>/<round>-<role>[-<model>].md` under the run's main tree, replaces the attachments folder beside it with the `--attach` files (leaving no folder when none are given), and prints the answer's path; writes no domain state or call record |
| `lgtm hook <driver>` | records a hook event of a harness session; your harness runs it |
| `lgtm report [--open]` | serves the report on the run (time, tokens, cache, cost and waiting by task, role, model and session) and prints its address until stopped; `--open` also opens it in the browser |

A command either reads or changes state, and a read is safe to run at any time; [SETTINGS.md](skills/setup-lgtm/SETTINGS.md) says which is which.

`lgtm` keeps the runs in `~/.local/share/lgtm/lgtm.db`, on Windows in `%LocalAppData%\lgtm\lgtm.db`; every path on every system is in [SETTINGS.md](skills/setup-lgtm/SETTINGS.md). It reads the session journals of Claude Code, Codex and Antigravity CLI through the drivers of [smith](https://github.com/hakastein/smith); prices are LiteLLM's.

## Development

```bash
go vet ./... && go test ./...
```

[AGENTS.md](AGENTS.md) says where a change goes and what has to change together.
