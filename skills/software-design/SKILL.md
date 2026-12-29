---
name: software-design
description: The principles by which code is designed, written and reviewed.
user-invocable: false
---

# Software design

- SRP and deep modules, with no pass-through wrappers. A file that a change would leave with several jobs is split in the same change.
- Acyclic dependencies, from the edges (transport, UI, scripts) to the domain.
- Information hiding: a module exports what the production code of another module calls.
- Ports at I/O or where two real implementations exist.
- A single source of truth for every piece of state.
- Reuse before writing: look first at what the language, the installed libraries, the platform and the repository already do.
- Before you rely on how a library or the platform behaves, check it in its source, its documentation or with a probe.
- Name the realistic N of every hot path and what one action costs at it.
