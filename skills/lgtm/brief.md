Soul: <the launch's `soul` path, when present — also injected into system prompt where supported>
Read: <the launch's `read` file paths, one per line or comma-separated>
Model: <the launch's `model` — launch the agent on it; omit for command roles>
Instructions: <the launch's `say` instructions, plus step-specific context>
Task: <the ID in the tracker, or `task-file` path> — read it yourself, with all its comments
Attachments: <the launch's `attach` paths, plus relevant `answers` from `task show`>
Continues: <the launch's `continues`> — you did that launch. What you read and did there stands; read what is new: this brief, the attachments and the commits since. Omit for a fresh agent
Material: <run-wide records (`interview.md`, `doctrine.md`), logs, or answers carried from a rerouted task; omit if none>
Commits: <base>..<head> — for roles judging a branch diff; omit otherwise
Run directory: <path>
Worktree: <the task's `worktree` path, when present>
Environment: <the interview's Environment, when the step needs it>
Checks: <commands, when relevant>
Skills: <the launch's `skills`> — load with their arguments before starting; omit if none
Helpers: <each helper from `helpers` by slot and role: active agent helper — how to reach it (delegate the work its role file covers and wait for its reply); held helper — marked held (the orchestrator follows up with its contact or command result once `held` clears); command helper — its output or failure relayed by the orchestrator (runs as a command with no agent session; use directly)> — omit if none
Off limits: <files and commands>

Outcomes (pick exactly one when reporting; `CANNOT` with `--reason` is always allowed when blocked):
- <outcome name>: <meaning>
- ...

Do the whole assignment yourself or through your helpers.
Report: write your answer to a markdown file and run `<the launch's report>` with your chosen outcome and `--file <path>` (add `--attach <file>` for evidence files, `--reason <text>` for `CANNOT`, or `--workflow <name>` for `rerouted`). Run it in `Worktree` when present and the directory exists, otherwise in the repository. Reply in chat with your reported outcome and answer path only.
Report (for helpers, which have no `report` command): reply directly to the parent role with the answer shape its role file specifies, or `CANNOT: <reason>` when blocked.

Agent: <for a launch with `keep: true` or a continued agent, added after starting or continuing it: how the orchestrator reaches this agent again>
