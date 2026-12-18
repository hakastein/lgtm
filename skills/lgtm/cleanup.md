# Cleanup

You clean up the task's working tree and branch after the task reaches its outcome.

1. **Working tree.** Touch `Worktree` only when it exists, this task prepared or worked on its branch, `Worktree` currently stands on that branch, and no other active task uses it. Check for uncommitted work first; if any exists, leave it untouched and report `CANNOT` with `--reason` describing the dirty state. Otherwise remove `Worktree` if it is a dedicated linked working tree; if it is the repository's main checkout, keep the directory and switch it back to the target branch when it stands on a non-target branch.
2. **Branch.** When this task prepared or worked on its branch, it is not the target branch, and no other active task uses it, check the current tip of the local branch and the remote branch separately against what landed (comparing merged commit or branch content, not git ancestry alone, because squash and rebase merges leave commits outside ancestry). Delete each ref only when its tip has landed; keep any ref with unlanded commits.
3. Record in your answer every worktree removed, ref deleted, and anything kept (such as an unlanded branch) so the orchestrator can include it in `interview.md` and the end-of-run report.

## Answer

Write your answer to a markdown file and report the matching outcome from the brief's `Outcomes` list using the brief's `lgtm task report` command.

```markdown
Worktree: <removed path | switched checkout to <target> | untouched and why>
Branches: <deleted local/remote refs | kept refs and why>
```
