---
name: module-design
description: Designs and reviews module boundaries, dependency direction, encapsulation, state ownership and hot-path scale so software stays deep, cohesive and easy to change.
user-invocable: false
---

# Module design

A module earns its place by owning **one body of knowledge** — one reason to change — and hiding the complexity of that concern behind a small interface (**depth**).

## Cohesion and depth (SRP)

- **Deep, never a dump.** Depth hides the mechanics of *one* concern behind a small interface. Bundling independent concerns (HTTP transport + container lifecycle; page shell + virtual windowing + search; external API client + domain decisions) behind one entry point violates SRP: when changing or testing A forces setting up B, or a file changes for unrelated reasons, split along those responsibilities.
- **Split by responsibility and state ownership, not line count.** Apply the **deletion test** against shallow fragmentation: a module whose interface is nearly as complex as its body — a pass-through wrapper, a boolean-flag dispatcher, or a data bag assembled in one place only to be unpacked in another — is merged into its caller or callee.

## Acyclic dependencies (DAG)

- Dependencies between packages, modules, classes and stateful hooks form a **directed acyclic graph** from entry points downward:
  `entry points / transport / UI / script adapters -> stateful coordination & domain -> pure rules & types`.
- Lower layers know nothing of who calls them, whether they are visible on screen, or which transport, CLI flag or script invoked them.
- A cycle — or a mutable callback holder, render-time ref reassignment, or proxy context created to bridge a cycle or smuggle props past memoization — marks a misplaced responsibility. Remove the cycle by lifting coordination to the parent or moving shared state downward.

## Encapsulation and visibility

- **Exported means called by production code of another module.** Keep pure rules, helpers, constants, state fields and internal types private to the module that owns their data when no external production module calls them.
- **The interface is the test surface.** Callers and tests cross the same interface (`test-design`). Never add test-only exports, parameters, injected clocks/hooks with a single production value, or interface methods/options without a caller in this task.

## Seams and external dependencies (DIP)

- Accept external I/O dependencies at construction or call rather than creating them inside domain logic.
- Introduce an abstract interface (port) only where behaviour genuinely varies across it: an external I/O boundary or at least two real implementations. A core module speaks its own domain types and plain errors; a thin adapter at the edge translates HTTP, SQL, subprocesses, UI events or embedded scripts into that core and maps errors back.

## Single source of state

- Store each mutable or reactive fact in **one** owner; derive everything else from it on read or render.
- Never mirror the same fact across sibling fields, refs, caches or version counters kept in sync by effects or callbacks. Key cached or per-entity state by entity identity and version so stale entries become unreachable automatically.
- Construct stateful objects into a valid state or return scoped handles/leases whose type prevents out-of-order calls, rather than requiring callers to invoke lifecycle methods in a hidden sequence.

## Reuse and hot-path scale

- Verify what the standard library, installed dependencies, platform and neighbouring modules in the repository already solve before designing custom machinery. Extend a sound existing mechanism when it fits without special cases; replace it whole when it does not.
- Size hot paths against realistic cardinality $N$ (files, rows, events, requests, concurrent sessions). Updating, rendering or querying one item performs work proportional to what changed — never avoidable $O(N)$ re-renders, DOM scans, queries or allocations inside a loop.
