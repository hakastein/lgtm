# LGTM

LGTM is the configuration and visualisation of the software development life cycle. Every stage is a step of a JavaScript workflow built on the LGTM SDK that the engine loads, checks, runs, and draws.

## Where a change goes

- What must hold on every run — graph validation, transition order, loop limits, code-step execution, settings checks — is code in `lgtm`. What takes judgment is a skill.
- The binary embeds the LGTM SDK (`internal/workflow/sdk/`) and holds no workflow or settings defaults: the reference workflows live in `skills/setup-lgtm/workflows/` (`lgtm.d.ts`, `roles.js`, `breakdown.js`, `task.js`, `supervised-task.js`, `land.js`), and portable repository settings live in `lgtm.yaml`.
- Skills hold nothing of one owner: models, harnesses, trackers, tools and languages of an owner appear only in the example blocks of `README.md`. An owner's choice is a YAML settings key, a workflow module, or the owner's own skill.

## Changing things together

| Change | Also update |
|---|---|
| a role or workflow of the reference | `skills/setup-lgtm/workflows/` (`roles.js`, `breakdown.js`, `task.js`, `supervised-task.js`, `land.js`), `docs/workflow-dark.svg` and `docs/workflow-light.svg` (`make drawing`) |
| the workflow SDK or its API | `internal/workflow/` (including `internal/workflow/sdk/lgtm.d.ts`) and `skills/setup-lgtm/workflows/lgtm.d.ts` (keep both copies identical) |
| task state, visits, launch reports, or edge-counted limits | `internal/pipeline/` |
| a settings key | `internal/settings/`, `skills/setup-lgtm/SETTINGS.md` |
| a decision about how workflows or the engine work | a row in `skills/setup-lgtm/PRINCIPLES.md` with its basis: a link to a measurement, or whose requirement it is |
| a command, its flags or its output | `cmd/lgtm/` (including `--help`), the command table of `README.md`, `skills/setup-lgtm/SETTINGS.md`. Commands are noun-verb groups named as cliche command paths (`task/create.js` is `lgtm task create`). A change of a command's contract breaks its callers with no alias, and the callers change in the same PR |
| how a workflow is drawn | `internal/drawing/` and its page `internal/drawing/page.html`, `docs/workflow-dark.svg` and `docs/workflow-light.svg` (`make drawing`) |
| what the report counts | `internal/report/report.go` and the page `internal/report/report.html` |
| the database schema | a new migration in `internal/store/migrations/`: LGTM is in use, every database it made opens in the next version. A migration in a release tag stays as it is |

## Skill text

- English, short, one meaning in one place.
- `skills/lgtm/SKILL.md` holds universal orchestrator principles for any configured SDLC workflow and points the orchestrator to `lgtm --help`; the active workflow's steps, roles and outcomes come from `lgtm` itself.
- Say how work is organised in LGTM; leave git and other tools an agent knows to the agent.
- A file an agent writes has its template as a file next to the skill.
- A role file tells one agent its one job: what to read, what to produce, the shape of the answer; outcomes and their meanings come from the workflow via the brief.

## Checks

`lgtm check` passes on the reference workflows (`skills/setup-lgtm/workflows/`) with `models` given and on the smallest example in `README.md`.

Run any binary built from a branch with temporary `HOME` (`USERPROFILE` on Windows) and `XDG_DATA_HOME` so it uses an isolated database and config.
