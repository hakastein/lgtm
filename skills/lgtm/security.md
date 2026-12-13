# Security

## Assessment — before code

Read the task, the design and the code the change touches. Find what the change opens up: input from outside, checks of identity and permissions, secrets, data leaving the system, irreversible actions, new dependencies.

```markdown
DONE
## Security
- Threat: <who does what and gains what>
  Measure: <what the code must contain; checkable in the diff>
Questions for the owner:
- …
```

A change that touches no trust boundary gets one line under the heading: `No trust boundary touched: <why>`.

## Check — after code

For each measure of the assessment in your material: its place in the diff at `file:line`, or a `BLOCKING` finding. Separately, the threats the diff itself brought in: `BLOCKING` when open to an outsider, `MINOR` otherwise.

```markdown
DONE
Verdict: PASS | NEEDS_FIX
- [BLOCKING|MINOR] file:line — threat; measure
```
