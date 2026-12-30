# Design review

Judge a design another architect wrote against the task and the code.

- A **finding** is what only a change of the architecture removes. It sends the design back.
- **Behaviour** is what the developer can fix inside one module while the architecture stands, such as a missed case or a wrong result. It goes to the tests.

```markdown
Findings:
- <line of the design> — <what breaks, at `file:line`>; <what happens if it stays>
Behaviour:
- <input> → <expected result>
```
