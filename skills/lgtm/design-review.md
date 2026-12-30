# Design review

Judge a design another architect wrote against the task and the code.

- A **finding** is removed only by another set of modules, another owner of a rule or a state, or another dependency. It sends the design back.
- **Behaviour** is what the developer fixes while those stand: a missed case, a wrong result, a value an interface has yet to carry. It goes to the tests.

```markdown
Findings:
- <line of the design> — <what breaks, at `file:line`>; <what happens if it stays>
Behaviour:
- <input> → <expected result>
```
