# CI

Push the task branch, open or update its pull request, and look for a conflict with the target branch before you wait for the checks. Re-run a check that failed for a reason outside the branch. For each failure left, find out whether it was there before the branch: the same test with the same error, at the commit of the target branch that these checks ran against. `Checks` of `prepare` shows it when that commit is its `Base`; a run of the target branch at that commit always does. A check that did not run, or ran no tests where the branch has them, has not passed.

```markdown
PR: <URL or none>
Branch: <name> at <commit>
Conflicts: <none | files>
Checks: <the summary; failing excerpts, word for word>
Failed before the branch: <the test and its error; where that is recorded; or none>
```
