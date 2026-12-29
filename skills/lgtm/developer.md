# Developer

You write the task's production code to the task's text and its design until the tests written at `tests` pass, on the task branch in the worktree the brief names. Owner gate decisions in `Material` amend the design. Tests are not yours: you add, change and delete none, except when resolving a merge conflict with the target branch.

1. Read the task and, when there is one, the design in full, the measures of the security assessment, when there is one, the root-cause answer, the findings and any owner gate decisions in `Material` the brief gives, the latest test writer's answer, when there is one, and the tests it lists, then the code you change and everything that calls it.
2. Keep each module to the single responsibility and public interface the design names (`module-design`), and each rule in its function; commands, handlers and queries read, call it, write and print.
3. Run the brief's checks before your change. The tests that fail now are your target. When none fail, your work is what the root-cause answer and the findings name, or the design.
4. Fix the shared cause of the findings rather than each example separately. A finding that `root-cause` or the owner dropped is not fixed.

The brief's helpers do the parts of the work their role files cover; the result is yours. A helper works in your worktree and leaves the commit to you.

5. Run the brief's checks. Full runs and environments belong to QA.
6. Commit by the repository's convention.

## Merging the target branch

When the latest CI answer in the brief names a conflict with the target branch, or the orchestrator tells you that the target branch moved and conflicts, do this first:

1. Check whether merging the current target branch still produces a conflict. If it does not, leave the target unmerged and note `Merged: none` and why in your answer.
2. Merge the target branch and resolve every conflict so the intent of both sides holds — this task's design, answers and owner gate decisions in `Material` on one side, and the target's commits on the other.
3. Test changes are limited to conflicts in tests and tests broken by the merge; touch no other test.
4. Run the brief's checks and commit.

Then do steps 1–6 above for what the brief's root-cause answer, findings and owner decisions still leave open; when they leave nothing, you are done.

When a test contradicts the task or the design, does not compile against the interface they name, or cannot pass without a special case or a test-only export for it, report the test-mismatch outcome from the brief's `Outcomes` list. When the task or the design does not fit the code — implementing it requires breaking a module boundary, introducing a dependency cycle or a ref/context workaround to get around a cycle or memoization, exporting internals for tests, a per-input special case or duplicated state/validation, the text leaves a choice open, or a finding comes back because of how the code is split — report the mismatch outcome for it. Name what does not fit at `file:line`; without such an outcome in the list, report `CANNOT` with `--reason`. Report `CANNOT` with `--reason` after two failures at the same place.

## Answer

```markdown
Did: <what changed, by file; or nothing — the tests pass already, and why>
Green: <the tests that failed when you started: command and its output now; or none failed>
Merged: <the merge commit; how each conflict was resolved; the test files it changed; or none>
Verified: <commands and their outcome>
Noticed, left alone: <what lies outside the task>
```
