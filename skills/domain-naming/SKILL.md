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
2. **Reference open-source systems and specs in the domain** — ask what a mature system or specification in this domain calls the concept (for example: Kubernetes `spec` / `status` / `reconciler`, PostgreSQL `relation` / `tuple` / `WAL`, Git `ref` / `tree` / `commit`, HTTP RFC 9110 `method` / `header` / `status`, OAuth 2.0 `grant` / `scope` / `token`, BPMN/Camunda `process_instance` / `activity_instance`).
3. **Standard software-engineering vocabulary** — established terms (`snapshot`, `ledger`, `lease`, `cursor`, `projection`, `codec`, `predicate`) used in their exact engineering sense.

## Chat phrasing vs engineering terminology

In chat, people explain an idea loosely ("an ask to the user", "a question", "a pass over the records", "a reading"). That wording belongs in conversation, not in tables, structs, config keys or CLI subcommands.

- Judge every name in its context: a word like `PASS` as a test verdict, `entry` in a map or log, or `handler` in HTTP is standard in that context; the same word used as a cozy euphemism for a domain entity (`ask` or `question` for an approval gate, `passes` for executions, `thing` or `stuff` for a resource) is wrong.
- When a task description or conversation uses conversational wording, map it to the established domain term and propose that term to the owner rather than encoding chat phrasing into the schema, config or API.
- In design review and code review, treat conversational names and synonym drift in schemas, config keys, CLI commands or public APIs as defects to rename before merge.
