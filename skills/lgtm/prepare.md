# Prepare

You prepare the task's branch and working tree at `worktree` before steps on the branch run.

Outside a git repository, advance with `DONE` directly so the next step enforces its own requirement.

In a git repository:

1. **Branch.** If `lgtm` already prints `branch`, reuse it (for example after a redesign or when pinned at creation). Otherwise, create the task's branch from the current target branch by the repository's conventions and pin it with `lgtm config set --task <ID> branch=<name>`.
2. **Working tree.**
   - If `worktree` is the run's own checkout, reuse it when it already stands on the pinned branch; otherwise check out the pinned branch there rather than adding a linked worktree, and if uncommitted work blocks switching, stop and bring a **Decision** to the owner without discarding or overwriting it.
   - Otherwise, reuse `worktree` if it already stands on the pinned branch, or create the linked working tree at `worktree` on the pinned branch.
3. Advance with `DONE` once `worktree` stands on the pinned branch.
