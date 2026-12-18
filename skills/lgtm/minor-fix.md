# Minor Fix

Read **Minor** and the section labelled for your role; skip the other section.

## Minor (for everyone)

A fix is minor only when all three hold:

- all of it follows from the remark or the failure, with nothing to choose between;
- the behaviour the task and the design describe stays as it is;
- no test is added, changed or deleted.

Texts, comments, formatting and a linter's complaint are the usual cases. A merge of the target branch, a test failed by the branch, or any change to a test is never minor. When in doubt, it is not minor.

The owner's explicit choice of this path stands above this definition, a change to a test included.

## Classifying (for CI and landing)

Check for a conflict with the target branch before waiting on or re-running checks. A check failure caused outside the branch is re-run rather than reported as a failure; a remark on pull request text alone changes no commit and is edited in place.

When several remarks, failures or conflicts occur together, choose the outcome from the brief's `Outcomes` list by the first rule that holds:

- design change (at `landing`, where a redesign outcome is declared) — at least one remark changes what the approved design says;
- conflict — the branch conflicts with the target branch;
- minor fix — all items satisfy **Minor**;
- full fix — everything else.

For a minor fix, quote the exact remark or failure (and any owner override of the minor criteria) so the developer at the minor-fix step works only from that quote, without helpers.

## Making it (for the developer)

This section replaces everything in your role file above `## Answer`; keep the answer shape from `## Answer`.

1. Read only the remark or the failure the brief quotes, the lines it names and what refers to them; skip the task, its comments and the design.
2. Change only what that requires, by yourself, without helpers.
3. Run the brief's checks and commit by the repository's convention; leave pushing to CI.
4. Pick the matching outcome from the brief's `Outcomes` list and follow the brief's `Report` instructions.

When a condition of **Minor** does not hold (including when a wording change breaks a test that asserts it) and the brief quotes no owner override for it, undo your uncommitted changes and report the full-fix outcome from the brief's `Outcomes` list (or `CANNOT` with `--reason` if none is declared), naming which condition failed.
