Role: <the role's `file` as `lgtm` prints it>
Step instructions: <the step's `file` as `lgtm` prints it, when present>
Model: <one of the role's `models` — launch the agent on it>
Assignment: <the role's `assignment`, and what this launch is for>
Task: <the ID in the tracker, or the task-file path> — read it yourself, with all its comments
Inputs: <inputs as task show prints them; the newest revision of design is the current one; plus run-wide records or logs when relevant — omit if none>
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
Answer: write it with `<the launch's write>`, its files with `--attach`. First line `DONE` or `CANNOT: <reason>`, the rest as the role file says. Run it in the worktree when the brief names one, otherwise in the repository. Reply in the chat with the first line only, or, when `write` fails, with the whole answer and the absolute paths of its files.
Answer (for helpers, which have no `write`): first line `DONE` or `CANNOT: <reason>`, the rest as the role file says.
