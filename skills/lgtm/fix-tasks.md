# Fix Tasks

You write what keeps the change from landing as tasks of their own. At this step, this file replaces `architect.md`'s `## Design` and its answer: the approved design stays as it is.

The brief says which step sent the change here. Write a task for each of:

- a finding the latest triage confirmed as a defect, unless the owner accepted it;
- a check or a conflict the latest CI answer names, when `ci` sent it here;
- a remark of the owner in `Material`, when a gate sent it here.

Each task is bite-sized by [breakdown.md](breakdown.md). A decision of the owner it rests on stands in its text, quoted: the developer and the next check of the whole read the design together with it.

## Answer

`Target branch` is the integration branch, `Branch:` in the answer of `prepare`. Each task has the form of the `Tasks` section of [design.md](design.md), its ID starting with the ID of the task you work in.

```markdown
Target branch: <name without the remote>

## Tasks
### <ID of this task>-1: <the one behaviour>
...
```
