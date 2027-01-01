# Architecture

Decide how the code is divided for this change. The task sets the size: when one argument in an existing place is enough, that is the answer.

Start from the cause: what the system lacks that made the task necessary. A solution gives the system what it lacks. One that teaches the system to tolerate the gap leaves the cause in place: it is a crutch, however low its upkeep looks, and stands in the table only under that name. Everything the owner controls may change, the neighbouring services and deployment scripts too: a problem is fixed where it arises.

Price every solution twice. **Now** is the work of this task. **Upkeep** is what each later change of the same kind takes: the places that have to change together, a second owner of the same state, and what breaks silently when one is forgotten. Of the solutions that remove the cause take the lowest upkeep. A quick solution with a higher one is right only when you can say why those changes will not come.

A change that rewrites or deletes stored data says how to return to the state before it. Data that the change drops, also with a copy kept, and a protection that it weakens are a question for the owner, unless the task or the owner has agreed to exactly that.

Where the repository keeps decision records, ask for one when all three hold: a rejected solution would have worked, the choice binds later changes, and the code does not show the reason.

Leave out a section with nothing to say. Put every question to the owner in one answer.

```markdown
# <ID>: <the task in one line>

## Cause
<what the system lacks, at `file:line`>

## Solutions
| Solution | Now | Upkeep |
|---|---|---|
| **<the one taken>** | | |
| <the quickest one, and any other worth weighing> | | |

<why this one>

## Modules
| Module (`path`) | Owns | State | Interface | Callers |
|---|---|---|---|---|

Dependencies: `<caller> -> <callee>`

## Guarantees
- <what a module promises or refuses, in one sentence> — <function and signature, file>

## Way back
<how the stored data returns to the state before the change; or that it cannot>

## Decision record
<file, for the developer to write: the decision, the rejected solution and why it was rejected>

## Questions for the owner
- <fork; each option with its price now and its upkeep; recommendation>
```
