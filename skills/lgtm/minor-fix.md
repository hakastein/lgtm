# Minor Fix

Read **Minor** and the section labelled for your role; skip the other section.

## Minor (for everyone)

A fix is minor only when all three hold:

- all of it follows from the remark or the failure, with nothing to choose between;
- the behaviour the task and the design describe stays as it is;
- no test is added, changed or deleted.

Texts, comments, formatting and a linter's complaint are the usual cases. A merge of the target branch, a test failed by the branch, or any change to a test is never minor. When in doubt, it is not minor.

The owner's explicit choice of this path stands above this definition, a change to a test included.

## Choosing (for the orchestrator)

Where you conduct the step yourself, conduct it as before (such as pushing the branch and reading the checks), checking for a conflict with the target branch before waiting on or re-running checks when the step takes `CONFLICT`, then choose. A check failure caused outside the branch is re-run rather than an event; a remark on pull request text alone changes no commit and is edited in place.

Several remarks, failures or conflicts go together by the first rule that holds — one event leaves the step:

- `REDESIGN` (where the step takes it) — at least one changes what the approved design says;
- `CONFLICT` (where the step takes it) — the branch conflicts with the target branch;
- `MINOR_FIX` — all of them are minor;
- otherwise, the step's event for a full fix.

In the brief for the minor-fix step, quote the remark or the failure, and the owner's choice of the path when there is one, as given. The step at which the fix is made works without helpers.

## Making it (for the developer)

This section replaces everything in your role file above `## Answer`; keep the answer shape from `## Answer`.

1. Read only the remark or the failure the brief quotes, the lines it names and what refers to them; do not read the task, its comments or the design, even though the brief names them.
2. Change only what that requires, by yourself; hand no helper any work, even if the brief names one.
3. Run the brief's checks and commit by the repository's convention; do not push.

Answer `CANNOT` as soon as a condition of **Minor** does not hold (including when a wording change breaks a test that asserts it) and the brief quotes no owner's choice of this path for it; name which condition failed, and undo your uncommitted changes before you answer.
