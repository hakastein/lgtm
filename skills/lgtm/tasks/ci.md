# CI

Push the task branch, open or update its pull request, and look for a conflict with the target branch before you wait for the checks. Re-run a check that failed for a reason outside the branch. One that fails the same way on the target branch is not a failure of this branch: name it in the answer and leave it out of the outcome. A check that did not start, or ran no tests where the branch has them, has not passed.

```markdown
PR: <URL or none>
Branch: <name> at <commit>
Conflicts: <none | files>
Checks: <the summary; failing excerpts, word for word>
Fails on the target branch too: <checks, with the run that shows it; or none>
```
