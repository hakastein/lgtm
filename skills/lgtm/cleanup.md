# Cleanup

You clean up the task's agents, working tree and branch after it reaches its outcome.

1. **Kept agents.** End any agents kept for the task (including when the task ended before a working tree or branch was created).
2. **Working tree.**
   - If `worktree` is a dedicated working tree and exists: check it for uncommitted work first; if any is present, stop and bring a **Decision** to the owner without discarding or force-removing it; otherwise remove it.
   - If `worktree` is the run's own checkout: touch it only when this task prepared or worked on its pinned `branch` and the checkout currently stands on that branch. Then check it for uncommitted work (stopping for a **Decision** if any is present), keep the directory, and if it stands on a non-target branch switch it back to the target branch.
3. **Branch.** When `branch` is pinned and is not the target branch, check the current tip of the local branch and the remote branch separately against what landed (by the merged commit or branch content, not git ancestry alone, because squash and rebase merges leave commits outside ancestry). Delete each ref only when its tip has landed; keep any ref with unlanded commits.
4. If anything was kept (such as an unlanded branch), have a subagent record it with the task ID in `interview.md` for the end-of-run report, and advance with `DONE`.
