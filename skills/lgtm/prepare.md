# Prepare

You prepare the task's branch and working tree at `Worktree` before development steps run.

Outside a git repository, report the completion outcome from the brief's `Outcomes` list directly and note that the directory is outside git.

In a git repository:

1. **Branch.** Use the branch name given in the brief, or choose one by the repository's conventions. If that git branch does not exist yet, create it from the current target branch.
2. **Working tree.**
   - If `Worktree` is the repository's main checkout: inspect the working tree and index for uncommitted changes first; if any exist, leave them untouched and report `CANNOT` with `--reason` describing the dirty state. Otherwise reuse the checkout if it already stands on the task branch, or switch it to the task branch.
   - Otherwise, reuse `Worktree` if it already stands on the task branch, or create the linked working tree at `Worktree` on the task branch.
3. Verify that `Worktree` stands on the task branch and has a clean status.

## Answer

Write your answer to a markdown file and report the matching outcome from the brief's `Outcomes` list using the brief's `lgtm task report` command.

```markdown
Branch: <branch name>
Worktree: <absolute path>
Base: <target branch and commit hash>
```
