Soul: <`soul` of the launch>
Instructions: <`instructions` in their order: text as printed, files as paths>
Task: <the ID in the tracker, or `task-file`> — read it yourself, with its comments
Attachments: <`attachments` and the files under `commands`, as paths; what an answer attached lies in the folder beside it, under the same name>
Owner: <every decision of the owner on this task: their words, and the one line they answer>
Facts: <blockers and how they ended; the environment; what is off limits; what is still open with the owner>
Commits: <base>..<head> — for a role that judges a branch: the whole branch on the first round and for an assignment over the whole branch, else since the last reviewed commit
Run directory: <path>
Worktree: <`worktree`, when it exists>
Checks: <commands>
Skills: <`skills`> — load them before you start
Helpers: <by role: how to reach each, or that it is held>

Outcomes, exactly one, or `CANNOT` with `--reason` when you are blocked:
- <name>: <meaning>

Do the whole assignment yourself or through your helpers. Write the answer to a markdown file and run, in `Worktree` when it exists, `<report of the launch>`; `--attach <file>` adds evidence. Reply in chat with the outcome and the path only. <For a helper instead: reply to the role that called you.>
Agent: <for a launch with `resume`: how to reach this agent again>
