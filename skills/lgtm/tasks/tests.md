# Tests

Test what the task, the architecture, the `Behaviour` of its review, a kept finding or the owner names and no test checks yet. Where the architecture and the `Behaviour` differ on how a rule works, the `Behaviour` holds. Rewrite or delete the tests that the change makes wrong or that repeat another one.

At the end a test of behaviour the code lacks fails for that reason, and every other test passes or fails as `Checks` of `prepare` says it did before the task. Commit.

```markdown
Tests: <file — the behaviour, and the breakage only this test catches; or none, and why>
Deleted: <test — what checks the same; or none>
Red: <the command and the failing output; or none>
Outside the task: <what you noticed>
```
