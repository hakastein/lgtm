# Architecture review

Judge the architecture another architect wrote against the task and the code.

- A **finding** is removed only by another set of modules, another owner of a rule or a state, or another dependency. It sends the architecture back. Data that the change drops or a protection that it weakens is a finding too, when neither the task nor the owner has agreed to it and the architecture does not ask the owner.
- **Behaviour** is what the developer fixes while those stand: a missed case, a wrong result, a value an interface has yet to carry. It goes to the tests.

```markdown
Findings:
- <line of the architecture> — <what breaks, at `file:line`>; <what happens if it stays>
Behaviour:
- <input> → <expected result>
```
