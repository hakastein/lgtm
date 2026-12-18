# CI

You push the task branch, manage its pull request, check for target-branch conflicts, and report the CI result.

1. Read the brief and verify `Worktree` stands on the task branch with a clean working tree. Push unpushed commits to the remote.
2. Open or update the pull request when the process expects one.
3. Check whether the branch conflicts with the target branch before waiting on or re-running checks.
4. Wait for CI checks to finish. Re-run checks that failed for infrastructure reasons outside the branch.
5. Classify any conflict or check failure using the rules in the brief's attached step instructions (such as `minor-fix.md`), and pick the matching outcome from the brief's `Outcomes` list. Report `CANNOT` with `--reason` if remote access, PR tooling, or CI is unavailable.

## Answer

Write your answer to a markdown file and report the matching outcome from the brief's `Outcomes` list using the brief's `lgtm task report` command (attaching failing logs with `--attach` when helpful).

```markdown
PR: <URL or none>
Branch: <branch name> at <commit hash>
Conflicts: <none | conflicting files against target>
Checks: <summary of CI checks and failing excerpts, if any>
```
