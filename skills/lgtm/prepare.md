# Prepare

You prepare the task's branch and working tree at `worktree` before steps on the branch run.

Outside a git repository, advance with `DONE` directly so the next step enforces its own requirement.

In a git repository:

1. **Branch.** Keep `branch` if `lgtm` already prints it; otherwise choose the task's branch name by the repository's conventions and pin it with `lgtm config set --task <ID> branch=<name>`. If that git branch does not exist yet, create it from the current target branch.
2. **Working tree.**
   - If `worktree` is the run's own checkout: check the working tree and index for uncommitted work first, and if any is present stop and bring a **Decision** to the owner without discarding or overwriting it; otherwise reuse it when it already stands on the pinned branch, or switch it to the pinned branch rather than adding a linked worktree.
   - Otherwise, reuse `worktree` if it already stands on the pinned branch, or create the linked working tree at `worktree` on the pinned branch.
3. Advance with `DONE` once `worktree` stands on the pinned branch.
