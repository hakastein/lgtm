# Fix tasks

Turn what keeps the parent item from being accepted into tasks: the defects of the latest triage that the owner has not accepted, what the latest CI answer names, the owner's remarks, whichever sent the change here. Findings with one source are one task, and a task delivers one behaviour that can be verified on its own.

```markdown
Target branch: <`Merged into:` in the answer of `prepare`>

## Tasks
### <ID of this task>-1: <title>
What to build: <the behaviour from the user's side; what happens now; the owner's decision it rests on, quoted>
Acceptance criteria:
- <checkable result>
Blocked by: <IDs of tasks in this list; or none>
```
