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
- <the rule: what it guarantees and what it refuses, in one sentence> — <function and signature, file, private unless called by another module's production code>; <where it is moved from, when it exists elsewhere>

## Traps
- <where the code tempts the developer to break a boundary, an owner of state or a guarantee, and why>

## Texts
- <document or place> — <what it tells, and to whom>

## QA scenarios
- <an action of the result's consumer, including realistic scale N> → <what counts as failure>

## Questions for the owner
- <fork at `file:line`, code of each option, architectural cost, recommendation>
