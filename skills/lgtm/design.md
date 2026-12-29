# <ID>: <the task in one line>

## Cause
<what the system lacks, at `file:line`, and verified library/platform/scale facts — 1–4 sentences>

## Modules
| Module (`path`) | Owns (one responsibility) | Knows nothing of | State owned | Public interface (external production callers only) | Callers |
|---|---|---|---|---|---|

Dependencies (DAG, `caller -> callee`, zero cycles):
- `<caller> -> <callee>`

## Solution
- <decision: data and its owner, order of application, hot-path cost in N, what existing mechanism/library is reused or replaced — file> — <why; what was considered instead>

## Rules
- <the rule, with what it refuses> — <function and signature, file, private unless called by another module's production code>; <where it is moved from, when it exists elsewhere>

## Traps
- <where the developer will go wrong, and why>

## Texts
- <document or place> — <what it tells, and to whom>

## QA scenarios
- <an action of the result's consumer, including realistic scale N> → <what counts as failure>

## Questions for the owner
- <fork at `file:line`, code of each option, architectural cost, recommendation>
