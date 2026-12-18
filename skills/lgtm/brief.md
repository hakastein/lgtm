Role: <the role's `file` as `lgtm` prints it>
Step instructions: <the step's `file` as `lgtm` prints it, when present>
Model: <one of the role's `models` — launch the agent on it>
Assignment: <the role's `assignment`, and what this launch is for>
Task: <the ID in the tracker, or the task-file path> — read it yourself, with all its comments
Answers: <answers as task show prints them> — read those your role file names; the newest answer of design is the design in force
Continues: <the launch's `continues`> — you did that launch. What you read and did there stands; read what is new: this brief, the answers and the commits since. Omit it for a new agent
Material: <run-wide records or logs, when relevant — include `interview.md` when the owner has decided something on this task at a gate; omit if none>
Commits: <base>..<head> — for roles judging a branch diff; omit otherwise
Run directory: <path>
Worktree: <the task's `worktree` as `lgtm` prints it, when on a branch>
Branch: <the task's `branch` as `lgtm` prints it, when on a branch>
Environment: <the interview's Environment, when the step needs it>
Checks: <commands, when relevant>
Skills: <the role's `skills`> — load with their arguments before starting
Tools: <the role's `tools`> — mandatory; one unavailable means the answer is `CANNOT`
Helpers: <each of the role's `helpers`: its role, and how to reach it> — hand a helper the part of the work its role file covers, and wait for its answer
Off limits: <files and commands>

Do the whole assignment yourself or through your helpers.
Answer: write it with `<the launch's write>`, its files with `--attach`. First line `DONE` or `CANNOT: <reason>`, the rest as the role file says. Run it in the worktree when the brief names one, otherwise in the repository. Reply in the chat with the first line only, or with the whole answer when `write` fails.
Answer (for helpers, which have no `write`): first line `DONE` or `CANNOT: <reason>`, the rest as the role file says.

Agent: <for a launch with `persistent` or a continued agent, added after starting or continuing it: how the orchestrator reaches this agent again>
