---
name: domain-naming
description: Name entities, schemas, types, config keys, CLI commands, events and docs in established open-source engineering terminology instead of conversational chat phrasing.
user-invocable: false
---

# Domain Naming

Name code, schemas, config keys, CLI commands, states, events and documentation the way mature open-source systems in the same domain do — never carry conversational chat phrasing into identifiers.

## Where a name comes from

Check in order before coining anything:

1. **This repository** — its glossary, ADRs, schema, config keys and public API. Keep one canonical term per concept across code, storage, CLI and docs (ubiquitous language); never introduce a synonym for an existing concept or reuse one term for two concepts.
2. **Reference open-source systems and specs in the domain** — ask what a mature system in this domain calls the concept (for example, workflow engines use `workflow` / `workflow_instance` / `step_instance`, state machines use `state` / `transition` / `guard` / `event`, databases and protocols use their established RFC/SQL/POSIX terms).
3. **Standard software-engineering vocabulary** — established terms (`snapshot`, `ledger`, `lease`, `cursor`, `projection`, `codec`, `predicate`) used in their exact engineering sense.

## Chat phrasing vs engineering terminology

In chat, people explain an idea loosely ("a pass through the workflow", "an ask to the owner", "a question", "a reading", "a run"). That wording belongs in conversation, not in tables, structs, config keys or CLI subcommands.

- Judge every name in its context: a word like `PASS` as a test verdict, `entry` in a map or log, or `handler` in HTTP is standard in that context; the same word used as a cozy euphemism for a domain entity (`passes` for workflow executions, `ask` or `question` for an approval gate, bare `machine` for a workflow) is wrong.
- When a task description or conversation uses conversational wording, map it to the established domain term and propose that term to the owner rather than encoding chat phrasing into the schema, config or API.
- In design review and code review, treat conversational names and synonym drift in schemas, config keys, CLI commands or public APIs as defects to rename before merge.
