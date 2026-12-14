# LGTM

## Where a change goes

- What must hold on every run — the order of steps, merging, checks — is code in `lgtm`. What takes judgment is a skill.
- Settings name things and say where they go. Instructions for an agent are a skill; a settings key never carries prose to follow.
- Skills hold nothing of one owner: models, harnesses, trackers, tools and languages appear only in `lgtm.example.yaml`. An owner's choice is a settings key or the owner's own skill.

## Changing things together

| Change | Also update |
|---|---|
| a built-in role or a built-in workflow | `internal/settings/defaults.yaml`, the diagram in `skills/lgtm/SKILL.md`, `SETTINGS.md`, `README.md` |
| a step or an outcome | `internal/workflow/`, the step table in `skills/lgtm/SKILL.md` |
| a settings key | `internal/settings/`, `SETTINGS.md`, `lgtm.example.yaml` |
| a decision about how LGTM works | a row in `PRINCIPLES.md` with its basis: a link to a measurement, or whose requirement it is |
| what the report counts | `internal/report/report.go` and the page `internal/report/report.html` |
| the database schema | a new migration in `internal/store/migrations/`: LGTM is in use, every database it made opens in the next version. A migration in a release tag stays as it is |

## Skill text

- English, short, one meaning in one place.
- Say how work is organised in LGTM; leave git and other tools an agent knows to the agent.
- A file an agent writes has its template as a file next to the skill.
- A role file tells one agent its one job: what to read, what to produce, the shape of the answer.

## Checks

`make go`. Its tests hold that `lgtm config` accepts `lgtm.example.yaml`, the smallest settings file in `README.md` and the repository's `lgtm.yaml`.
