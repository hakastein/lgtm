---
name: test-design
description: Decides where a rule lives in the code and at which one level a test checks it, so that a suite stays small, fast and able to fail.
user-invocable: false
---

# Test design

A test earns its place by a **breakage**: a change of the production code that makes this test fail and no other. Name the breakage before you write the test, review it or ask for it. A test without one goes.

## One behaviour, one level

Each behaviour is checked once, in full, at the level that owns it. The level above checks only that it is connected.

| Level | Owns | Tests there |
|---|---|---|
| Rule: a function from values to a decision | what is allowed, refused, computed or chosen, with every case and every message | a table of cases on values built in the test; no files, processes, network or clock |
| Storage or another real dependency | what the dependency itself decides: queries, constraints, transactions, migrations | the real dependency, one test per thing it decides; the cases of a rule stay with the rule |
| Entry point: a command, a handler, a page | parsing of input, the order of calls, the printed or returned shape | the real program, one scenario per entry point, with one refusal to show that refusals reach the caller |

A list, a table or a setting in the code is data, and its author reads it there. A test that repeats its entries breaks on every edit of the data and on no mistake of the code. Test what applies the data, on the few entries that differ for it.

Before you write a test, look for the one that already checks the behaviour at any level. Extend its table, or move it to the level that owns it and delete the old one.

## A rule that only the program can reach

When checking a rule takes a started program, a database or a stubbed neighbour, the code is in the wrong place. A condition inside a command or a handler, next to its reads and writes, is the usual case. The rule becomes a function in the module that owns its data: it takes the state it judges as values and returns the decision; the entry point reads, calls it, writes and prints. The test follows the rule there.

This is a matter of the design: a test through the program in its place makes the wrong structure permanent.

## Races and order

A race is a write based on a state that has changed since it was read. Put the check into the write, inside the transaction, and test it in sequence: read, change the state, write, expect the refusal. Threads, sleeps, lock files and pauses in helper programs are signs that the check stands too far from the write.

## Shape

- A test reads as a sentence of the specification: its name is the rule, its body is state, one call, one result. A scenario that walks through ten rules is ten rows of a table at the rule's level.
- Compare the whole result with a literal: one comparison in place of a row of assertions on its fields.
- Programs, documents, database rows and other inputs of more than a few lines are files in the test data directory. An input that is itself the case, such as one malformed line, stays in the table.
- Setup longer than the check, or tests several times longer than the code they check, mean a wrong level or a missing function: go back to the table above.

## Findings that ask for a test

A review that asks for a test names the breakage it would catch. When a test catches that breakage already, the finding is answered by its name. Otherwise it is a new row at the level that owns the behaviour, whatever level the finding proposes.
