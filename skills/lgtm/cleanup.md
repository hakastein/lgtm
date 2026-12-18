# Cleanup

You clean up the task's agents, working tree and branch after it reaches its outcome.

1. **Kept agents.** End any agents kept for the task (including when the task ended before a working tree or branch was created).
2. **Working tree.** Touch `worktree` only when it exists, this task prepared or worked on its pinned `branch`, `worktree` currently stands on that branch, and no other active task uses it. Check it for uncommitted work first; if any is present, stop and bring a **Decision** to the owner without discarding or force-removing it. Otherwise, remove `worktree` if it is a dedicated working tree; if it is the run's own checkout, keep the directory and, if it stands on a non-target branch, switch it back to the target branch.
3. **Branch.** When this task prepared or worked on its pinned `branch`, it is not the target branch, and no other active task uses it, check the current tip of the local branch and the remote branch separately against what landed (by the merged commit or branch content, not git ancestry alone, because squash and rebase merges leave commits outside ancestry). Delete each ref only when its tip has landed; keep any ref with unlanded commits.
4. If anything was kept (such as an unlanded branch), have a subagent record it with the task ID in `interview.md` for the end-of-run report.
5. Advance with `DONE`.
