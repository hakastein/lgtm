# Fix Tasks

You write what keeps the change from landing as tasks of their own. At this step, this file replaces `architect.md`'s `## Design` and its answer.

The brief says which step sent the change here. Write a task for each of:

- a finding the latest triage confirmed as a defect, unless the owner accepted it;
- a check or a conflict the latest CI answer names, when `ci` sent it here;
- a remark of the owner in `Material`, when a gate sent it here.

Findings with one source are one task. A task delivers one behaviour that is verified on its own. A decision of the owner it rests on stands in its text, quoted.

## Answer

The ID of each task starts with the ID of the task you work in.

```markdown
Target branch: <`Branch:` in the answer of `prepare`, without the remote>

## Tasks
### <ID of this task>-1: <title>
What to build: <the behaviour, from the user's side; what happens now>
Acceptance criteria:
- <checkable result>
Blocked by: <IDs of tasks in this list; or none>
```
