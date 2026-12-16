# LGTM

LGTM is the configuration and visualisation of the software development life cycle. Every stage is a step of a workflow in the settings that the engine prints, enforces and draws.

## Where a change goes

- What must hold on every run — the order of steps, merging, checks — is code in `lgtm`. What takes judgment is a skill.
- Settings name things and say where they go. Instructions for an agent are a skill; a settings key never carries prose to follow.
- Skills hold nothing of one owner: models, harnesses, trackers, tools and languages appear only in `lgtm.example.yaml`. An owner's choice is a settings key or the owner's own skill.

## Changing things together

| Change | Also update |
|---|---|
| a built-in role or the built-in pipeline | `internal/settings/defaults.yaml`, `skills/setup-lgtm/SETTINGS.md`, `README.md` |
| a step or an outcome | `internal/pipeline/` |
| a settings key | `internal/settings/`, `skills/setup-lgtm/SETTINGS.md`, `skills/setup-lgtm/lgtm.example.yaml` |
| a decision about how the pipeline works | a row in `skills/setup-lgtm/PRINCIPLES.md` with its basis: a link to a measurement, or whose requirement it is |
| a command, its flags or its output | `cmd/lgtm/` (including `--help`), the command table of `README.md`, `skills/setup-lgtm/SETTINGS.md`. Commands are noun-verb groups named as cliche command paths (`task/create.js` is `lgtm task create`). A change of a command's contract breaks its callers with no alias, and the callers change in the same PR |
| what the report counts | `internal/report/report.go` and the page `internal/report/report.html` |
| the database schema | a new migration in `internal/store/migrations/`: LGTM is in use, every database it made opens in the next version. A migration in a release tag stays as it is |

## Skill text

- English, short, one meaning in one place.
- `skills/lgtm/SKILL.md` holds universal orchestrator principles for any configured SDLC workflow and points the orchestrator to `lgtm --help`; the active workflow's steps, roles and events come from `lgtm` itself.
- Say how work is organised in LGTM; leave git and other tools an agent knows to the agent.
- A file an agent writes has its template as a file next to the skill.
- A role file tells one agent its one job: what to read, what to produce, the shape of the answer.

## Checks

`lgtm.example.yaml` passes `lgtm config`; so does the smallest settings file in `README.md`.

Run any binary built from a branch with temporary `XDG_DATA_HOME` and `XDG_CONFIG_HOME` so it uses an isolated database and config.
