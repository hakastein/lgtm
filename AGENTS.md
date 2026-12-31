# LGTM

LGTM describes and runs a process. A workflow is that process: roles, steps, outcomes, transitions and the owner's decisions, written as a finite state machine in JavaScript on the LGTM SDK, which the engine loads, checks, runs, and draws. The process this repository describes in its reference workflows is the software development life cycle; the engine, the SDK and `skills/lgtm/SKILL.md` serve any process, such as writing a book.

Judge a change of a workflow as a change of the process: what the people and agents in it do differently, and why that is better. The graph follows from the answer.

## Where a change goes

- What must hold on every run — graph validation, transition order, loop limits, code-step execution, settings checks — is code in `lgtm`. What takes judgment is a skill.
- The binary embeds the LGTM SDK (`internal/workflow/sdk/`) and holds no workflow or settings defaults: the reference workflows live in `skills/setup-lgtm/workflows/` (`lgtm.d.ts`, `roles.js`, `task.js`, `supervised-task.js`, `acceptance.js`), and portable repository settings live in `lgtm.yaml`.
- Skills hold nothing of one owner: models, harnesses, trackers, tools and languages of an owner appear only in the example blocks of `README.md`. An owner's choice is a YAML settings key, a workflow module, or the owner's own skill.

## Changing things together

| Change | Also update |
|---|---|
| a role or workflow of the reference | `skills/setup-lgtm/workflows/` (`roles.js`, `task.js`, `supervised-task.js`, `acceptance.js`), `docs/workflow-dark.svg` and `docs/workflow-light.svg` (`make drawing`) |
| the workflow SDK or its API | `internal/workflow/` (including `internal/workflow/sdk/lgtm.d.ts`) and `skills/setup-lgtm/workflows/lgtm.d.ts` (keep both copies identical) |
| task state, visits, launches and their reports, moves between steps, edge-counted limits, `lgtm check` of a workflow, or `lgtm workflow walk` | `internal/pipeline/` |
| a settings key | `internal/settings/`, `skills/setup-lgtm/SETTINGS.md` |
| a decision about how workflows or the engine work | a row in `skills/setup-lgtm/PRINCIPLES.md` with its basis: a link to a measurement, or whose requirement it is |
| a command, its flags or its output | `cmd/lgtm/` (including `--help`), the command table of `README.md`, `skills/setup-lgtm/SETTINGS.md`. Commands are noun-verb groups named as cliche command paths (`task/create.js` is `lgtm task create`). A change of a command's contract breaks its callers with no alias, and the callers change in the same PR |
| how a workflow is drawn | `internal/drawing/` and its page `internal/drawing/page.html`, `docs/workflow-dark.svg` and `docs/workflow-light.svg` (`make drawing`) |
| what the report counts | `internal/report/report.go`, the page `internal/report/report.html`, and the views of `lgtm report show` in `cmd/lgtm/view.go` |
| the database schema | a new migration in `internal/store/migrations/`: LGTM is in use, every database it made opens in the next version. A migration in a release tag stays as it is |

## Skill text

- English, short, one meaning in one place.
- `skills/lgtm/roles/orchestrator.md` says what the orchestrator answers for, and `skills/lgtm/SKILL.md` how it runs any configured workflow; the skill points the orchestrator to `lgtm --help`; the active workflow's steps, roles and outcomes come from `lgtm` itself.
- Say how work is organised in LGTM; leave git and other tools an agent knows to the agent.
- The template of an answer ends the file of its task. A shape that several tasks share is a file of its own in `templates/`.
- `roles/` says what an agent answers for, `tasks/` what it does in one slot and the shape of its answer. A slot of the workflow puts them together with `addInstruction`; a file never says which of its parts to read. Outcomes and their meanings come from the workflow via the brief.
- The reference roles and tasks speak of software. Another process brings roles and tasks of its own.
- An agent knows its craft. A line of a skill says what this process asks for beyond that, and stays when an eval on real input shows that the answer is worse without it.

## Checks

`lgtm check` passes on the reference workflows (`skills/setup-lgtm/workflows/`) with `models` given and on the smallest example in `README.md`.

Run any binary built from a branch with temporary `HOME` (`USERPROFILE` on Windows) and `XDG_DATA_HOME` so it uses an isolated database and config.
