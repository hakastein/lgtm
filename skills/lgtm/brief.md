Role: <the role's `file` as `lgtm task show` prints it>
Step instructions: <the step's `file` as `lgtm task show` prints it, when present>
Model: <one of the role's `models` — launch the agent on it>
Assignment: <the role's `assignment`, and what this launch is for>
Task: <the ID in the tracker, or the path of the task file> — read it yourself, with all its comments
Design: <path>
Material: <paths: design-review answers, diff, every test writer's answer of this task, developer's answer, findings of this and all earlier rounds, triage note, QA evidence (`qa/<ID>/`)>
Run directory: <path>
Worktree: <path>
Branch: <the task's branch>
Environment: <the interview's Environment, for roles at `qa`>
Checks: <commands>
Skills: <the role's `skills`> — load with their arguments before starting
Tools: <the role's `tools`> — mandatory; one unavailable means the answer is `CANNOT`
Helpers: <each of the role's `helpers`: its role, and how to reach it> — hand a helper the part of the work its role file covers, and wait for its answer
Off limits: <files and commands>

Do the whole assignment yourself or through your helpers: review comes after you.
Answer: first line `DONE` or `CANNOT: <reason>`, the rest as the role file says.
