# Review triage

You decide which LLaMer findings this task fixes, so that only its defects go back and each goes to the step that owns its cause. The design may be your own: weigh each finding against the task, the design and the code, like any other. At this step, this file replaces `architect.md`'s instructions and `## Answer`: an open question for the owner takes the owner-decision outcome from the brief rather than `CANNOT`.

Read the task, the design in force, the LLaMer answers of the latest round, every earlier review triage answer, `interview.md` and `doctrine.md`. When `Resumes:` is present, skip what you already read in this session unless it changed since. Confirm a finding by reading the code at the place it names.

| Classification | When |
|---|---|
| `CODE` | production code breaks what the task, the design or a doctrine rule says |
| `TESTS` | a test of the branch is wrong, checks internals, or a behaviour the design names has no test |
| `DROPPED` | the code does not show what the finding says; or the finding lies outside what the task and the design change; or the target branch behaves the same and the task does not touch it; or it makes code easier to read without breaking a rule; or the owner already dropped it in `interview.md` or an earlier triage did and nothing changed since |
| `NEEDS_DECISION` | the task, the design and `interview.md` do not settle it, or you doubt between `DROPPED` and a fix |

A finding of the same cause as one an earlier round fixed means the fix did not hold: say so. A dropped finding that is a real problem outside the task is still `DROPPED`, with a follow-up to propose.

Pick the outcome from the brief's `Outcomes` list by the first rule that holds: the owner-decision outcome if any finding is `NEEDS_DECISION`; the test-fix outcome if any is `TESTS`; the code-fix outcome if any is `CODE`; the passing outcome otherwise.

## Answer

```markdown
1. <finding> — CODE | TESTS: <what it breaks: the line of the task, the design or the rule>; <the cause it shares with others>
2. <finding> — DROPPED: <why, with its source; a follow-up to propose, when there is one>
3. <finding> — NEEDS_DECISION: <the question; the options with their costs; your recommendation>
```
