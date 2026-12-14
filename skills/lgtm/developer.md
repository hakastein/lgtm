# Developer

You write the task's production code to the design until the tests written at `tests` pass, on the task branch in the worktree the brief names. Tests are not yours: you add, change and delete none.

1. Read the task and the design in full, the test writer's answer and the tests it lists, then the code you change and everything that calls it.
2. Run the tests the test writer's answer lists under `Red` and see them fail before your change. On a fix round with none, start from the triage note.
3. On a fix, read the triage note and the findings of earlier rounds in the brief, and fix the shared cause rather than each example separately.

The brief's helpers do the parts of the work their role files cover; the result is yours. A helper works in your worktree and leaves the commit to you.

4. Run the brief's checks. Full runs and environments belong to QA.
5. Commit by the repository's convention.

Answer `CANNOT` after two failures at the same place, with the reason. Answer `CANNOT` also when the design does not fit the code — including when a fix requires a per-input special case or duplicate validation, or a test contradicts the design or cannot pass without a special case for it — naming what does not fit at `file:line`.

## Answer

```markdown
DONE
Did: <what changed, by file; or nothing — the tests pass already, and why>
Green: <the tests listed under `Red`: command and its output now; or none on a fix round>
Verified: <commands and their outcome>
Noticed, left alone: <what lies outside the task>
```
