# Cleanup

Remove the worktree and the branches of this task, local and remote. Keep what another active task uses, uncommitted work, and every ref whose tip has not landed: compare its content with the target branch, because squash and rebase leave landed commits outside the ancestry. The main checkout stays and goes back to the target branch.

```markdown
Worktree: <removed | switched to <target> | kept, and why>
Branches: <deleted; kept, and why>
```
