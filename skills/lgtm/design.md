# Design

Name what the system lacks that made this task necessary, and design the change that gives it that. A solution that teaches the system to tolerate the gap leaves the cause in place. The task sets the size: when one argument in an existing place is enough, that is the design.

Everything the owner controls may change, the neighbouring services and deployment scripts too: a problem is fixed where it arises.

Fill in the template. Leave out a section with nothing to say. Put every question to the owner in one answer, each with its options, their cost and your recommendation.

```markdown
# <ID>: <the task in one line>

## Cause
<what the system lacks, at `file:line`>

## Modules
| Module (`path`) | Owns | State | Interface | Callers |
|---|---|---|---|---|

Dependencies: `<caller> -> <callee>`

## Solution
- <decision> — <why; what was considered instead>

## Guarantees
- <what a module promises or refuses, in one sentence> — <function and signature, file>

## Texts
- <document> — <what it has to tell, and to whom>

## QA scenarios
- <what the consumer does> → <what counts as failure>

## Questions for the owner
- <fork; options with their cost; recommendation>
```
