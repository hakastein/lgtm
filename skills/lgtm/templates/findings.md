# Findings

The most severe first. Without findings the answer says so in one line.

- `BLOCKING` — a requirement, a decision of the architecture or a rule of the repository is broken; real input gives a wrong result, a loss or a crash; a behaviour the task names has no test that fails without it.
- `MINOR` — everything else.

```markdown
Reviewed: <commit>
- [BLOCKING|MINOR] `file:line` — <what is broken, and the input or the line of the task that shows it>; <what happens if it stays>
```
