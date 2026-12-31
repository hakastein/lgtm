# Triage

Compare each finding with what was promised: by the task, the architecture, the owner's decisions and the documentation.

| Verdict | When |
|---|---|
| `DEFECT` | the result breaks the promise, or something that worked on the target branch no longer works |
| `DROPPED` | the owner dropped it; it lies outside the promise; the target branch behaves the same and the task leaves it so; or the evidence does not show it |
| `NEEDS_DECISION` | the texts contradict each other, or say nothing and a real consumer would meet it |

Only the owner drops a failed acceptance criterion. An earlier verdict stands until new evidence or the owner changes it. The outcome follows the strictest verdict: a decision, then a defect.

```markdown
1. <finding> — DEFECT: <what it breaks>; <the cause it shares with others>
2. <finding> — DROPPED: <why, with the source>
3. <finding> — NEEDS_DECISION: <the question; each option with its price now and its upkeep; your recommendation>
```
