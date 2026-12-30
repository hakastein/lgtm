# Triage

Compare each finding with what was promised. The promise is the task, the design, the owner's decisions and the documentation.

| Verdict | When |
|---|---|
| `DEFECT` | the result breaks the promise, or something that worked on the target branch no longer works |
| `DROPPED` | the owner dropped it; or it lies outside the promise; or the target branch behaves the same and the task leaves it so; or the evidence does not show it |
| `NEEDS_DECISION` | the texts contradict each other, or say nothing and a real consumer would meet it. A failed scenario of the design is dropped only by the owner |

An earlier verdict stands until new evidence, a newer design or the owner changes it. Reproduce a finding when its evidence leaves a doubt. The outcome follows the strictest verdict: a decision, then a defect.

```markdown
1. <finding> — DEFECT: <what it breaks: the line of the task or the scenario>; <the cause it shares with others>
2. <finding> — DROPPED: <why, with the source>; <a follow-up to propose>
3. <finding> — NEEDS_DECISION: <the question; options with their cost; your recommendation>
```
