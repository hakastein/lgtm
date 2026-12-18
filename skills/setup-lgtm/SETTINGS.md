# LGTM settings and workflows

## Settings files and layers

| Order | Path | Holds |
|---|---|---|
| 1 | personal file, `~/.config/lgtm/lgtm.yaml` on Linux | what one person uses in every repository: `skill-dirs`, `models`, `harnesses`, `soul`, `hooks`, `limits`, `prices`, `allowed-programs` |
| 2 | `<repo>/lgtm.yaml` | portable repository settings that run on any machine with LGTM installed (`prices`, `soul`); in git |
| 3 | `<repo>/lgtm.local.yaml` | what one person uses in this repository only: `models`, `harnesses`, `hooks`, `limits`, `skill-dirs`, `soul`, `allowed-programs`; out of git |

`<repo>` is the run's directory, the repository's main tree, also when the working directory is in a linked worktree, so a branch's edits to `lgtm.yaml` or `lgtm/workflows/` take effect after the merge. Outside git, `<repo>` and the run's directory are the nearest of the working directory and its parents that holds `lgtm.yaml`, `lgtm.local.yaml` or `.lgtm/`, or the working directory itself when none does.

`lgtm` is in git where the directory or a parent holds `.git`, and finds the repository from that directory, not from `GIT_DIR`. The main tree is the one the repository's `config` file names, includes too: `core.worktree` when set, otherwise the directory whose `.git` is the repository's git directory or a `gitdir:` file naming it.

- **Supported:** a checkout and its linked worktrees, a submodule (which has a run of its own), a checkout with a separate git directory, and a bare repository whose parent directory holds a `.git` naming it, with worktrees beside it (there the run and its `lgtm.yaml` live in that parent directory).
- **Refused:** a linked worktree of a bare repository with no such parent, a linked worktree whose repository names no main tree, and a linked worktree of a repository that keeps `core.worktree` in `config.worktree` (`extensions.worktreeConfig`, which `git sparse-checkout` turns on in a submodule).
- **Taken as outside git:** a bare repository with no `.git` naming it, and a main tree named by `core.worktree` that holds no `.git`.

Settings are one flat set of keys, filled from five layers in order: the three files, the run values, and the task values. Before merging, `lgtm` decodes each layer strictly against the `Settings` schema by itself with case-sensitive keys, refusing unknown keys and type mismatches even where a later layer replaces them. Layers merge in order — maps merge key by key, lists and scalar values replace earlier ones whole, and `null` removes the key — and value rules (`prices`, `models`, `harnesses`, `hooks`, `limits`, `allowed-programs`) are validated on the merged settings.

**Trust boundary for `allowed-programs`:** `allowed-programs` is accepted only in the personal file and an untracked `<repo>/lgtm.local.yaml`. Setting `allowed-programs` in `<repo>/lgtm.yaml`, in a git-tracked `<repo>/lgtm.local.yaml`, or in `-f` files, `--set` pairs, or `lgtm config set` is refused.

When none of the three settings files exists, `lgtm` refuses with `no settings: none of <paths> exists; invoke the setup-lgtm skill to write one`.

## Workflow directories

Workflows are JavaScript modules built on the embedded LGTM SDK (`require("lgtm")`). `lgtm` discovers `*.js` files from two directories in precedence order:

| Precedence | Path | Scope |
|---|---|---|
| 1 (wins on name clash) | `<repo>/lgtm/workflows/*.js` | repository workflows; in git |
| 2 | `<configDir>/lgtm/workflows/*.js` | personal workflows (`~/.config/lgtm/workflows/*.js` on Linux) |

- A workflow's name is its filename without `.js` (must be a valid path segment).
- A workflow module exports `description` (a non-empty string) and `workflow` (a function returning a `StateMachine`).
- A `.js` file exporting neither (such as a shared `roles.js`) is treated as a helper library module and skipped during discovery.
- Workflow modules run in an embedded JavaScript engine with no Node.js filesystem or network APIs; workflow JS invokes external programs only through `sh` in `State.code` steps and `sm.addCheck` commands during `lgtm check`. Both are gated by `allowed-programs`, which checks executable names and passes workflow arguments through, so approving an interpreter approves any script it runs. Command roles (`brief.command(...)`) run outside `allowed-programs`: `lgtm check` checks command-role executables produced during the round-1 probe on `PATH` and the orchestrator runs the command.
- The reference workflow (`roles.js`, `task.js`) and SDK TypeScript declarations (`lgtm.d.ts`) sit in `workflows/` next to this file.
- When `lgtm task create` creates a task, `lgtm` snapshots every loaded `.js` module, the SDK version, a content digest, and the validated graph into the database. Subsequent edits to workflow files on disk do not affect existing tasks. Environment settings (`models`, `harnesses`, `limits`, `hooks`, `allowed-programs`, `soul`) are read live on every command.

## Run and task values

Run values and task values are stored in the database. `lgtm config set` stores run values, or task values with `--task <ID>`; `lgtm task create <ID>` accepts initial task values with `--set` and `-f`. Values take repeatable `-f <file>` settings files and dotted `<key>=<value>` pairs with YAML values. `-f` files apply first, then pairs, each in argument order; a pair sets its key whole.

```bash
lgtm config set 'models.architect=[<model>]'
lgtm task create T-1 --workflow task --reason "new feature" --set limits.<harness>.<window>=80 -f fast-lane.yaml
lgtm config set --task T-1 limits.<harness>.<window>=90
lgtm config unset --task T-1 limits.<harness>.<window>
```

`<key>=null` hides the key from lower layers. `lgtm config unset <key>...` removes stored keys so lower layers show again, and `lgtm config unset --all` removes the whole stored layer.

`lgtm config set` and `lgtm config unset` validate every `-f` file and pair before storing anything, and refuse any change that causes a currently valid run or task to stop loading. Broken stored values from an earlier settings change block no repair and can be fixed with `config set` or `config unset`.

## Commands

A command either reads or changes state, never both. Every refusal or failed check exits 1.

- **State-changing commands:** `run start`, `task create`, `task report`, `task relaunch`, `task advance`, `task delete`, `config set`, `config unset`. All except `run start` require a started run (`no run: lgtm run start`).
- **Read commands:** `workflow list`, `workflow draw`, `workflow show`, `workflow walk`, `check`, `config`, `limits`, `task show`, `task list`, `report`. Reads change no LGTM domain state (at most refreshing caches of harness journals and subscription windows) and answer from an empty state when no run exists. `lgtm check` also executes workflow `sm.addCheck` commands permitted by `allowed-programs`, which can have external effects.
- **Harness recorder:** `lgtm hook <driver>` records harness session events and always exits 0.

Naming rules: task IDs, workflow names, step names, role names, slot names, helper names, and model names in multi-model lists must be non-empty single path segments (`filepath.IsLocal`, not `.` or `..`, no leading `-`, no `/`, `\`, `"`, `'`, `` ` ``, or newline). Role, slot, helper, and multi-model names must not end in `.md`. `"default"` is reserved on role and slot names. `briefs` and `task.md` are reserved step names. Within a step, every launch (seated assignments and helpers) must produce an unambiguous `<slot>[-<model>]` stem.

- `lgtm run start` — starts the repository's run (or keeps the existing one) and prints its directory as YAML. Until it runs, `lgtm hook` records nothing and other state-changing commands refuse.
- `lgtm workflow list` — lists discovered workflows as YAML.
- `lgtm workflow draw [<name> | --task <id>]` — draws a workflow as a Mermaid flowchart showing nested machines, steps, roles/slots, outcomes, transition limits, and unlimited-loop warnings. With `--task <id>`, draws the task's snapshotted graph with its current step highlighted and loop counts shown without re-running JS.
- `lgtm workflow show [<name> | --task <id>]` — prints a workflow's built graph (and with `--task <id>`, current step, round, and taken counts) as YAML.
- `lgtm workflow walk <name> [step-outcome]...` — walks workflow `<name>` in memory without agents. Runs code-step JavaScript with a stubbed `sh` (returning empty stdout and stderr and exit code 0) and records every command it would invoke. Each outcome argument takes `OUTCOME`, `slot=OUTCOME,slot=OUTCOME`, `OUTCOME,OUTCOME` (including repeated outcomes on a single slot such as `PASS,PASS` or `slot=PASS,slot=PASS` for multi-model consensus paths), `OUTCOME:targetWorkflow`, or `step=OUTCOME`. Code steps consume only a matching `step=OUTCOME` (never a bare positional outcome): on dry-run success it overrides the returned outcome while keeping the step's `task.set` data; on a throwing dry-run error it supplies the outcome while discarding the throwing step's `task.set` data. Prints computed briefs, fired transitions (including group exits), and recorded code-step commands.
- `lgtm check [workflow]` — verifies all discovered workflows (or the named one) and settings, exiting 1 on failure. Builds and validates workflows, prints `WARN` (exit 0) for loops with no `limit` and no owner step, runs `sm.addCheck` checks through `allowed-programs`, probes round-1 step briefs for role/step files, `soul`, skills, command executables on `PATH`, `models`, and launch stem collisions, and checks `prices`, `hooks`, and `limits`. When a dynamic step callback throws on the empty probe task, `lgtm check` checks static role items and skips missing-`models` validation per affected assignment (unaffected assignments in the same step are still checked).
- `lgtm config [--task <id>]` — prints merged settings and `sources` (which layer set each key) as YAML, or per-layer validation errors.
- `lgtm config set [--task <id>] <key=value>... [-f file]...` — stores run or task values.
- `lgtm config unset [--task <id>] <key>... | --all` — removes stored run or task values.
- `lgtm limits [--task <id>]` — prints configured subscription windows prefixed with `ok`, `NEAR` (within 10 percentage points of limit), or `STOP` (limit reached or unread).
- `lgtm task create <id> --workflow <name> --reason <text> [--set key=value]... [-f file]...` — snapshots `<name>`, records `--reason`, enters the start state (running any initial code steps and computing/storing briefs once), and prints the task step as YAML.
- `lgtm task show <id>` — prints the task at its current step from stored briefs (without re-running JS), resolving live `models`, `harnesses`, `limits`/`held`, and per-model `continues`. `worktree` is printed even before the directory exists; `answers` holds active non-superseded answer files by step; `helpers` have no `report` command because they reply to their parent role.
- `lgtm task list` — prints every task of the run as YAML, sorted by ID.
- `lgtm task report <id> <slot> <outcome> --file <path> [--model <model>] [--attach <file>]... [--reason <text>] [--workflow <name>]` — validates `<outcome>` against the slot's declared outcomes (or `CANNOT` with `--reason`, or `rerouted` with an existing `--workflow`), copies `--file` and `--attach` files into `.lgtm/tasks/<id>/<step>/<round>[.<attempt>]-<slot>[-<model>].md` (and sibling attachments folder), records the report with `actor = agent` (so agent calls never trigger orchestrator hook warnings or misclassify sessions), and prints the recorded summary as YAML. Refuses empty files and duplicate reports before `task relaunch`.
- `lgtm task relaunch <id> <slot> [--model <model>]` — supersedes the launch's current report, opens the next attempt with `<round>.<attempt>` brief and answer paths, and prints the new launch as YAML.
- `lgtm task advance <id> [event] [--workflow <name>]` — advances `<id>` on its snapshotted workflow. At an agent step, takes no event and verifies every live launch reported a non-`CANNOT` outcome; at an owner step, takes the declared `<event>` (plus `--workflow` on `rerouted`). Evaluates transitions in declaration order, runs any entered `State.code` steps in the same call (committing task state in SQLite atomically only on success, while external side effects of commands that already ran remain; on failure, prints `workflow-file`, `workflow-digest`, `sdk-version`, executed commands with output/exit codes, and the error while leaving the task before the step), computes the next step's briefs, and prints the result as YAML. At a `rerouted` exit, prints `reroute` with the target workflow and active answers.
- `lgtm task delete <id>` — deletes an untouched task (still at its initial step with no history), its task values, and `.lgtm/tasks/<id>/`. Loads no settings so a task with broken values can be deleted.
- `lgtm hook <driver>` — records a harness hook event from stdin (`claude`, `codex`, `antigravity`). On `UserPromptSubmit` in an orchestrator session, emits near-limit warnings as `additionalContext`.
- `lgtm report [--open]` — ingests session journals and serves an HTML report of time, tokens, cache, cost, and owner waiting by task (including `workflow` and `reason`), role, model, and session.

## Platform paths

| File | Linux | macOS | Windows |
|---|---|---|---|
| personal settings | `$XDG_CONFIG_HOME/lgtm/lgtm.yaml` (`~/.config/lgtm/lgtm.yaml`) | `~/Library/Application Support/lgtm/lgtm.yaml` | `%AppData%\lgtm\lgtm.yaml` |
| personal workflows | `$XDG_CONFIG_HOME/lgtm/workflows/` (`~/.config/lgtm/workflows/`) | `~/Library/Application Support/lgtm/workflows/` | `%AppData%\lgtm\workflows\` |
| database | `$XDG_DATA_HOME/lgtm/lgtm.db` (`~/.local/share/lgtm/lgtm.db`) | as on Linux | `$XDG_DATA_HOME\lgtm\lgtm.db` when set, else `%LocalAppData%\lgtm\lgtm.db` |
| price list cache | `$XDG_CACHE_HOME/lgtm/prices.json` (`~/.cache/lgtm/prices.json`) | `~/Library/Caches/lgtm/prices.json` | `%LocalAppData%\lgtm\prices.json` |

## YAML settings keys

| Key | Meaning |
|---|---|
| `skill-dirs` | directories where harnesses and `lgtm` look up skills (`<name>/SKILL.md`) and bare role/step/soul files under `lgtm/`. Relative paths resolve from `<repo>`; `~/` expands from home |
| `models` | map of selector to non-empty list of non-empty model strings (no duplicates per selector). Resolved in specificity order: `<workflow>/<step>/<slot>` > `<workflow>/<step>/<role>` > `<step>/<slot>` > `<step>/<role>` > `<role>` > `default`. When a list has two or more models, each model runs as a separate launch and must be a valid path segment not ending in `.md`. Read live on every command |
| `harnesses` | map of selector to harness driver (`claude`, `codex`, `antigravity`), resolved in the same specificity order as `models` without `default`. Declares which harness subscription a command role spends so `limits` can hold it. Read live |
| `soul` | orchestrator's `SOUL.md` file (voice and language with the owner). Optional. Resolved as an absolute/`~` path, a path in `<repo>`, or a file under `lgtm/` in `skill-dirs` (such as `SOUL.md`). Individual roles can attach their own soul in workflow JS with `brief.soul(path)` |
| `hooks` | list of harness drivers (`claude`, `codex`, `antigravity`) that send `lgtm hook` events; `lgtm report` counts their sessions and `lgtm check` verifies their hook events |
| `limits.<harness>.<window>` | percentage (`0 < n <= 100`) of a harness subscription window (`five_hour`, `seven_day`, or whatever `lgtm limits` names) at which launches on that harness appear under `held` until reset. From 10 percentage points below, the orchestrator's prompt hook emits a warning. Read live |
| `prices` | required; LiteLLM model price list as an `https` URL (cached at most once a day) or local file path. Empty is refused |
| `allowed-programs` | list of non-empty executable names that workflow `State.code` steps (`sh`) and `sm.addCheck` tool checks are permitted to invoke; matches executable names only and passes workflow arguments through, so approving an interpreter approves scripts it runs. Accepted only in personal (`<configDir>/lgtm/lgtm.yaml`) and untracked local (`<repo>/lgtm.local.yaml`) settings; refused in `<repo>/lgtm.yaml`, a git-tracked `<repo>/lgtm.local.yaml`, and stored values. Read live |
