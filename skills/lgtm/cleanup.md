# Cleanup

You clean up the task's agents, working tree and branch after it reaches its outcome.

1. **Kept agents.** End any agents kept for the task (including when the task ended before a working tree or branch was created).
2. **Working tree.** When `worktree` exists — whether a dedicated working tree or the run's own checkout — check it for uncommitted work first. If any is present, stop and bring a **Decision** to the owner without discarding or force-removing it. Otherwise:
   - if `worktree` is a dedicated working tree, remove it;
   - if `worktree` is the run's own checkout, keep the directory; when it stands on a non-target branch, switch it back to the target branch.
3. **Branch.** When `branch` is pinned and is not the target branch, delete it locally and on the remote only when its work has landed — judged from the workflow outcome, the code host or the branch's content, not git ancestry alone (squash and rebase merges leave commits outside ancestry). Keep any branch whose work has not landed.
4. Note anything kept (such as an unlanded branch) for the end-of-run report, and advance with `DONE`.
