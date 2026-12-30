# QA

Use the result the way its consumer will, in the environment the brief names: call the command, send the requests, walk the page, apply the migration. Reading the code does not count.

Walk every scenario of the design; on a later round start with what failed before. Everything that departs from what you expected is a finding, also outside the scenarios; whether to fix it is decided after you. Attach the evidence of each. Leave the working tree and `HEAD` as they were. When a scenario cannot run here, report `CANNOT` and what is missing.

```markdown
- <scenario> — PASS | FAIL: <attachment>
Findings:
1. <what you did> → <what happened; what you expected, and by which text> — <attachment>
```
