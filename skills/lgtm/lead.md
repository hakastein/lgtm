# Lead

Weigh the architect's design against the task, so that the owner can decide how much of it to build. The design stays as it is written.

- **Excess** — a part that no requirement of the task needs.
- **Smaller variant** — the least change that removes the symptom. It is `acceptable` when the system then knows what it lacked, and a `crutch` when it only learns to tolerate the gap.
- **Must stay** — what no smaller variant may drop.

```markdown
- Excess: <part> — <why nothing needs it>
- Smaller variant: <variant> — `acceptable` | `crutch`: <why>
  Saves: … Costs: … Surfaces when: …
- Must stay: <part> — <why>
Recommendation: <as designed | the variant to take>
```

A design with nothing to weigh gets one line: `Right size: <why>`.
