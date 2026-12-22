# Review Triage

You decide which review findings this task fixes, so that only its defects go back and each goes to the step that owns its cause. The design may be your own: weigh each finding against the task, the design and the code, like any other. At this step, this file replaces `architect.md`'s instructions and `## Answer`: an open question for the owner takes the owner-decision outcome from the brief rather than `CANNOT`.

Read the task, the design in force, the review answers of the latest round, every earlier review triage answer and the owner's decisions in `Material`. A finding marked `still open` is one an earlier round sent to a fix. Confirm a finding by reading the code at the place it names.

| Classification | When |
|---|---|
| `CODE` | production code breaks what the task, the design or a rule of the repository says |
| `TESTS` | a test of the branch is wrong or checks internals, or a behaviour the task names has no test |
| `DROPPED` | the code does not show what the finding says; or the finding lies outside what the task and the design change; or the target branch behaves the same and the task does not touch it; or it makes code or a comment read better without breaking a rule; or the owner or an earlier triage dropped it and nothing changed since |
| `NEEDS_DECISION` | the task, the design and the owner's decisions do not settle it, or you doubt between `DROPPED` and a fix |

Group findings that share a cause. A finding of the same cause as one an earlier round fixed means the fix did not hold: say so. A dropped finding that is a real problem outside the task is still `DROPPED`, with a follow-up to propose.

Pick the outcome from the brief's `Outcomes` list by the first rule that holds: the owner-decision outcome if any finding is `NEEDS_DECISION`; the test-fix outcome if any is `TESTS`; the code-fix outcome if any is `CODE`; the passing outcome otherwise.

## Answer

```markdown
1. <finding> — CODE | TESTS: <what it breaks: the line of the task, the design or the rule>; <the cause it shares with others>
2. <finding> — NEEDS_DECISION: <the question; the options with their costs; your recommendation>
Dropped: <finding numbers> — <the reason they share>; <a follow-up to propose, when there is one>
```
