# Prepare

Put `Worktree` on the task branch with a clean status. Create the branch from the current target branch when it does not exist, named by the brief or by the repository's convention. Uncommitted work you find there stays untouched: report `CANNOT`. Outside git there is nothing to prepare: say so and report the outcome.

```markdown
Branch: <name>
Worktree: <absolute path>
Base: <target branch and commit>
```
