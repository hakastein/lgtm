# lgtm

A development pipeline that agents run and you control.

You hand over a queue of tasks. An orchestrator takes each one through design, design review, your approval, development, review, QA and landing, launching a fresh agent for every role. Which steps there are, which roles work at each, on which models, with which tools and skills — that is your settings file. `lgtm` holds every task to the steps, the transitions and their limits, and runs the checks before a run, so they hold on the tenth task the same as on the first.

```mermaid
flowchart LR
  start(( )) --> s0
  s0["design<br/>architect"]
  s1["design-review<br/>lead, security-assessment"]
  s2{{"approval<br/>owner"}}
  s3["development<br/>developer"]
  s4["review<br/>reviewer-task, reviewer-tests, security-check, architect-check"]
  s5{{"review-gate<br/>owner"}}
  s6["qa<br/>qa"]
  s7{{"qa-gate<br/>owner"}}
  s8(["landing"])
  s9(("dropped"))
  s10(("done"))
  s0 -->|"DONE"| s1
  s1 -->|"DONE"| s2
  s2 -->|"APPROVED"| s3
  s2 -.->|"CHANGES_REQUESTED ≤ 3"| s0
  s2 -->|"CHANGES_REQUESTED"| s9
  s3 -.->|"DESIGN_DOES_NOT_FIT ≤ 2"| s0
  s3 -->|"DESIGN_DOES_NOT_FIT"| s9
  s3 -->|"DONE"| s4
  s4 -.->|"NEEDS_FIX ≤ 3"| s3
  s4 -->|"NEEDS_FIX"| s5
  s4 -->|"PASS"| s6
  s5 -.->|"CHANGES_REQUESTED ≤ 1"| s0
  s5 -->|"CHANGES_REQUESTED"| s9
  s5 -.->|"NEEDS_FIX ≤ 2"| s3
  s5 -->|"NEEDS_FIX"| s9
  s5 -->|"PASS"| s6
  s6 -.->|"FAIL ≤ 3"| s3
  s6 -->|"FAIL"| s7
  s6 -->|"PASS"| s8
  s7 -.->|"CHANGES_REQUESTED ≤ 1"| s0
  s7 -->|"CHANGES_REQUESTED"| s9
  s7 -.->|"NEEDS_FIX ≤ 2"| s3
  s7 -->|"NEEDS_FIX"| s9
  s7 -->|"PASS"| s8
  s8 -->|"LANDED"| s10
  %% loop design → design-review → approval → design: approval CHANGES_REQUESTED → design ≤ 3
  %% loop design → design-review → approval → development → design: development DESIGN_DOES_NOT_FIT → design ≤ 2
  %% loop design → design-review → approval → development → review → review-gate → design: review-gate CHANGES_REQUESTED → design ≤ 1
  %% loop design → design-review → approval → development → review → review-gate → qa → qa-gate → design: qa-gate CHANGES_REQUESTED → design ≤ 1
  %% loop design → design-review → approval → development → review → qa → qa-gate → design: qa-gate CHANGES_REQUESTED → design ≤ 1
  %% loop development → review → development: review NEEDS_FIX → development ≤ 3
  %% loop development → review → review-gate → development: review-gate NEEDS_FIX → development ≤ 2
  %% loop development → review → review-gate → qa → development: qa FAIL → development ≤ 3
  %% loop development → review → review-gate → qa → qa-gate → development: qa-gate NEEDS_FIX → development ≤ 2
  %% loop development → review → qa → development: qa FAIL → development ≤ 3
  %% loop development → review → qa → qa-gate → development: qa-gate NEEDS_FIX → development ≤ 2
```

## Why

- **Your process, not ours.** One subscription or five, one harness or several, a review tool of your own in place of a reviewer agent: the pipeline is a state machine in your settings.
- **No endless loops.** Every loop of the pipeline passes a transition with a limit; `lgtm` refuses a pipeline with a loop that has none. A dashed arrow above is such a transition: review sends the work back to development three times, then the owner decides at `review-gate`.
- **You approve before code is written.** Every design reaches you once, whole: each decision with its reason, what a second agent thinks is excess, the threats and the measures against them.
- **A missing tool stops the run.** An agent left without the tool you require does the work "the way it can" and reports success. `lgtm check` finds it before the first task.
- **One concern per agent.** A reviewer that looks only at whether the task is done, another only at the tests, another only at security. Narrow passes find more than one general review.
- **The step lives outside the context.** `lgtm` keeps where every task stands, so context compaction loses nothing.
- **A run stops before your subscriptions run out.** `lgtm` reads the windows of each harness's subscription; the orchestrator hears of a window nearing your limit, and at the limit the roles on that harness wait for it to reset.
- **You see what a run cost.** Hooks in your harnesses name every session; `lgtm report` reads their journals and adds up time, tokens with cache, and cost at API prices by task, role and model, next to the time each task waited for you.

Every decision and what it rests on: [PRINCIPLES.md](skills/setup-lgtm/PRINCIPLES.md).

## Requirements

- a directory to work in; development, review and landing need it to be a git repository;
- an agent harness that reads skills and can launch child agents;
- for the report: hooks and session journals of Claude Code, Codex or Antigravity CLI;
- Linux, macOS or Windows x64.

## Install

Each [release](https://github.com/hakastein/lgtm/releases) has an archive for Linux and macOS, amd64 and arm64, with the `lgtm` binary and the skills:

```bash
curl -fsSL https://github.com/hakastein/lgtm/releases/latest/download/lgtm_linux_amd64.tar.gz | tar xz -C ~/.local/bin lgtm
```

On Windows, `lgtm_windows_amd64.zip` holds `lgtm.exe`; put it in a directory on `PATH`:

```powershell
Invoke-WebRequest https://github.com/hakastein/lgtm/releases/latest/download/lgtm_windows_amd64.zip -OutFile lgtm.zip
Expand-Archive lgtm.zip "$env:LOCALAPPDATA\Programs\lgtm"
```

Put the two directories from the archive's `skills/` where your harness reads skills.

With Go 1.26:

```bash
go install github.com/hakastein/lgtm/cmd/lgtm@latest
```

## Quick start

1. Invoke the `setup-lgtm` skill. It tells you what it will look through and change, looks at what you have, proposes the pipeline for this repository, writes your settings once you accept, adds the `lgtm hook` hooks to the harnesses you choose and runs `lgtm check`.
2. Invoke the `lgtm` skill with your tasks.

The smallest settings file that starts a run:

```yaml
skill-dirs: [~/.claude/skills]
models: [sonnet high]
```

## Settings

Three files, each a patch over the one before it:

| File | Holds |
|---|---|
| `~/.config/lgtm/lgtm.yaml`, `%AppData%\lgtm\lgtm.yaml` on Windows | what you use in every repository |
| `<repo>/lgtm.yaml` | what the team agreed for this repository; in git |
| `<repo>/lgtm.local.yaml` | where you depart from the team here; out of git |

`lgtm check` and `lgtm task <id>` take the same settings on the command line, `--set limits.claude.seven_day=80` or `-f fast-lane.yaml`, and keep them for the run or the task.

```yaml
skill-dirs: [~/.claude/skills, .claude/skills]
models: [sonnet high]

orchestrator:
  skills: [leading-our-runs]            # how you want a run led, as a skill of yours
  soul: ~/.config/lgtm/SOUL.md          # how the orchestrator speaks with you

pipeline:
  states:
    design-review:
      meta: {roles: [security-assessment]}     # the built-in lead is not seated
    review:
      meta: {roles: [reviewer-task, reviewer-comments, security-check, architect-check]}
      on:
        NEEDS_FIX:                             # five rounds of fixes, then the owner decides
          - {target: development, guard: {type: limit, params: {max: 5}}}
          - review-gate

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

Every key: [SETTINGS.md](skills/setup-lgtm/SETTINGS.md).

To share a setup, commit `lgtm.yaml` to the repository, or hand someone your file: `setup-lgtm` takes any settings file as a starting point.

## What's inside

**Skills**

| Skill | Does |
|---|---|
| [`lgtm`](skills/lgtm/SKILL.md) | the orchestrator: interview, the steps of a task, briefs, owner gates |
| [`setup-lgtm`](skills/setup-lgtm/SKILL.md) | explains the pipeline and writes your settings |

**Built-in roles**

| Role | Step | Job |
|---|---|---|
| [`architect`](skills/lgtm/architect.md) | design | the right change for the task: cause, solution, traps, QA scenarios |
| [`lead`](skills/lgtm/lead.md) | design-review | weighs the design: what is excess, the smallest variant and its price, what must stay |
| [`security-assessment`](skills/lgtm/security.md) | design-review | threats the change opens and the measures the code must contain |
| [`developer`](skills/lgtm/developer.md) | development | code and tests to the approved design |
| [`writer`](skills/lgtm/writer.md) | the developer's helper | the documents, comments and messages for people the developer asks for, true to the code and in the form of their genre |
| [`reviewer-task`](skills/lgtm/reviewer.md) | review | does the diff do what the task asks, and nothing beyond |
| [`reviewer-tests`](skills/lgtm/reviewer.md) | review | do the tests check the task's behaviour and fail without the change |
| [`security-check`](skills/lgtm/security.md) | review | are the measures in the diff |
| [`architect-check`](skills/lgtm/architect.md) | review | does the diff follow the design and the repository's rules |
| [`qa`](skills/lgtm/qa.md) | qa | uses the result the way its consumer will |

**The `lgtm` command**

| Command | Does |
|---|---|
| `lgtm check` | tells whether the pipeline can start: role files, skills, the orchestrator's soul, command roles' programs, tool checks, hook events of the harnesses in `hooks`, the subscription windows `limits` names; `-f` and `--set` give settings for the run |
| `lgtm config` | prints the merged settings and where each comes from, or what is wrong with them; `--task <id>` with the task's settings |
| `lgtm limits` | prints the subscription windows `limits` names against their limits |
| `lgtm pipeline` | draws the pipeline as a Mermaid flowchart with its loops and limits; `--task <id>` with the task's step and how often it took each limited transition |
| `lgtm task <id>` | prints the step a task stands at, the roles to launch and the events the step takes; `-f` and `--set` give settings for the task |
| `lgtm advance <id> <event>` | moves a task by the event its step ended with: `DONE`, `PASS`, `NEEDS_FIX` and the others of the step |
| `lgtm status` | prints the step of every task |
| `lgtm hook <driver>` | records a hook event of a harness session; your harness runs it |
| `lgtm report` | opens the report on the run in the browser: time, tokens, cache, cost and waiting by task, role, model and session; `--json` prints it |

`lgtm` keeps the runs in `~/.local/share/lgtm/lgtm.db`, on Windows in `%LocalAppData%\lgtm\lgtm.db`; every path on every system is in [SETTINGS.md](skills/setup-lgtm/SETTINGS.md). It reads the session journals of Claude Code, Codex and Antigravity CLI through the drivers of [smith](https://github.com/hakastein/smith); prices are LiteLLM's.

## Development

```bash
go vet ./... && go test ./...
```

[AGENTS.md](AGENTS.md) says where a change goes and what has to change together.
