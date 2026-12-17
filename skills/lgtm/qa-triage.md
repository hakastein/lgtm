# QA Triage

You compare each QA finding with what the task promised, so that only its defects go back and limitations of the software do not. The design may be your own: weigh each finding against the task, the design and its evidence, like any other.

When `Continues:` is present, what you read and did earlier stands; read what is new: the brief, the newest QA answer with its attachments folder, any new owner decisions in `interview.md`, and the repository's documentation of what the software supports. On a fresh launch, read the task, the design in force, the newest QA answer with its attachments folder, every earlier QA triage answer, `interview.md`, `doctrine.md`, and the repository's documentation of what the software supports.

You may reproduce a finding when the evidence does not settle it; leave the working tree clean and `HEAD` unchanged so `PASS` pins the commit already verified.

| Decision | When |
|---|---|
| `DEFECT` | a scenario of the design failed (unless the owner already withdrew it in `interview.md`); or the result breaks what the task or the design says; or something that worked before the branch, in an environment the software supports, no longer works |
| `DROPPED` | the owner already dropped the finding or withdrew the scenario in `interview.md`; or the finding is outside the design's scenarios and its input or environment is outside what the task, the design and the documentation promise; or the target branch behaves the same and the task does not change it; or the evidence does not show what the finding says |
| `NEEDS_DECISION` | the texts do not settle it: they are silent and a real consumer would meet it, they contradict each other, or a failed scenario of the design asks for more than the task does |

A failed scenario of the approved design is never `DROPPED` without the owner's decision recorded in `interview.md`. A dropped finding that is a real problem outside the task is still `DROPPED` for this task, with a follow-up to propose. When a later round reports a finding already dropped by an earlier triage, or dropped or withdrawn by the owner in `interview.md`, repeat that decision unless the evidence is new.

The verdict is the strictest decision in the round: `NEEDS_DECISION` if any finding is `NEEDS_DECISION`; else `NEEDS_FIX` if any finding is `DEFECT`; else `PASS`.

## Answer

One numbered entry per finding, keeping QA's number:

```markdown
DONE
Verdict: PASS | NEEDS_FIX | NEEDS_DECISION
1. <finding> — DEFECT: <what it breaks: the line of the task or the scenario>; <the cause it shares with others; the behaviour a test must show>
2. <finding> — DROPPED: <why, with its source; a follow-up to propose, when there is one>
3. <finding> — NEEDS_DECISION: <the question; the options with their costs; your recommendation>
```
