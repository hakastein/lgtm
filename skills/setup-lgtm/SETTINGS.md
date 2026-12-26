# LGTM settings and workflows

## Settings files and layers

| Order | Path | Holds |
|---|---|---|
| 1 | personal file, `~/.lgtm/lgtm.yaml` (`%USERPROFILE%\.lgtm\lgtm.yaml` on Windows) | what one person uses in every repository: `skill-dirs`, `models`, `harnesses`, `soul`, `hooks`, `limits`, `prices`, `allowed-programs` |
| 2 | `<repo>/lgtm.yaml` | portable repository settings that run on any machine with LGTM installed (`prices`, `soul`); in git |
| 3 | `<repo>/lgtm.local.yaml` | what one person uses in this repository only: `models`, `harnesses`, `hooks`, `limits`, `skill-dirs`, `soul`, `allowed-programs`; out of git |

`<repo>` is the run's directory, the repository's main tree, also when the working directory is in a linked worktree, so a branch's edits to `lgtm.yaml` or `.lgtm/workflows/` take effect after the merge. Outside git, `<repo>` and the run's directory are the nearest of the working directory and its parents that holds `lgtm.yaml`, `lgtm.local.yaml` or `.lgtm/` (except the personal `~/.lgtm/`), or the working directory itself when none does.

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
| 1 (wins on name clash) | `<repo>/.lgtm/workflows/*.js` | repository workflows; in git |
| 2 | `~/.lgtm/workflows/*.js` (`%USERPROFILE%\.lgtm\workflows\*.js` on Windows) | personal workflows, shared across repositories |

- A workflow's name is its filename without `.js` (must be a valid path segment).
- A workflow module exports `description` (a non-empty string) and `workflow` (a function returning a `Workflow`).
- A `.js` file exporting neither (such as a shared `roles.js`) is treated as a helper library module and skipped during discovery. Other files next to the modules, such as `.md` role files, are not read by discovery.
- Workflow modules run in an embedded JavaScript engine with no Node.js filesystem or network APIs. A workflow runs an external program only through `addCommand` on a brief, which [`allowed-programs`](#yaml-settings-keys) gates: each program must be listed there and found: a bare name on `PATH`, a path where it points, a relative one such as `./scripts/check.sh` in the directory the command runs in. The refusal names what was searched: the `PATH` directories, or the absolute path.
- The `addCommand` entries of all briefs and helpers of a step run once each, identical program and arguments once, when the task enters the step: in the worktree when it exists, otherwise in the repository, without a shell. Each command writes `.lgtm/tasks/<id>/commands/<step>/<round>-<n>.yaml` with `program`, `args`, `cwd`, `exit-code`, `stdout`, and `stderr`, plus `error` while there is no result; the launch or gate lists the files under `commands`.
- A workflow holds the process only. The model and the harness of every role come from `models` and `harnesses`.
- The reference workflows (`task.js`, `supervised-task.js`, `acceptance.js`), their roles (`roles.js`) and the SDK TypeScript declarations (`lgtm.d.ts`) sit in `workflows/` next to this file.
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

- **State-changing commands:** `run start`, `task create`, `task block`, `task report`, `task relaunch`, `task advance`, `task move`, `task delete`, `config set`, `config unset`. All except `run start` require a started run (`no run: lgtm run start`).
- **Read commands:** `workflow list`, `workflow draw`, `workflow show`, `workflow walk`, `check`, `config`, `limits`, `task show`, `task list`, `report`. Reads change no LGTM domain state (at most refreshing caches of harness journals and subscription windows) and answer from an empty state when no run exists. `lgtm check` and `lgtm workflow walk` run no command.
- **Harness recorder:** `lgtm hook <driver>` records harness session events and always exits 0.

Naming rules: task IDs, workflow names, step names, role names, slot names, helper names, and model names in multi-model lists must be non-empty single path segments (`filepath.IsLocal`, not `.` or `..`, no leading `-`, no `/`, `\`, `"`, `'`, `` ` ``, or newline). Role, slot, helper, and multi-model names must not end in `.md`. `"default"` is reserved on role and slot names. `briefs`, `commands`, and `task.md` are reserved step names. A role that helps one launch twice or more gets the helper slots `<slot>-<role>-1`, `-2`, and so on. Within a step, every launch (slots and helpers) must produce an unambiguous `<slot>[-<model>]` stem.

- `lgtm run start` — starts the repository's run (or keeps the existing one) and prints its directory as YAML. It writes `<repo>/.lgtm/.gitignore` (`/*`, `!/.gitignore`, `!/workflows/`) when absent, so `.lgtm/workflows/` is tracked and the rest of `.lgtm/` is not, and leaves an existing file as it is. A rule in a root `.gitignore` or `.git/info/exclude` that ignores `.lgtm/` hides the workflows from git; `lgtm` does not edit those files. Until it runs, `lgtm hook` records nothing and other state-changing commands refuse.
- `lgtm workflow list` — lists discovered workflows as YAML.
- `lgtm workflow draw [<name> | --task <id>] [--format html|svg] [--theme dark|light]` — prints a workflow drawn as nested state machines: every nested workflow is one state that opens as a machine of its own, and one line joins two states whatever number of outcomes it carries. `html` (the default) is a self-contained page where the owner selects a step or a line to see its outcomes and follows a way out of a nested workflow to where it leads; `svg` is a picture that animates one pass of a task, coloured by `--theme` (default `dark`). The main path follows the first declared outcome of every step that leads to a new step. Loops with no limit and no gate are marked. With `--task <id>`, draws the task's snapshotted graph with its current step highlighted and the used part of every limit, without re-running JS.
- `lgtm workflow show [<name> | --task <id>]` — prints a workflow's built graph (and with `--task <id>`, current step, round, and taken counts) as YAML.
- `lgtm workflow walk <name> [step-outcome]...` — walks workflow `<name>` in memory without agents and runs no command. Each outcome argument takes `OUTCOME`, `slot=OUTCOME,slot=OUTCOME`, `OUTCOME,OUTCOME` (including repeated outcomes on a single slot such as `PASS,PASS` or `slot=PASS,slot=PASS` for multi-model consensus paths), or `OUTCOME:targetWorkflow` with the `rerouted` outcome. It refuses the outcomes a run would refuse. Prints computed briefs with the commands (program and arguments) they ask for, and fired transitions (including nested-workflow exits).
- `lgtm check [workflow]` — verifies all discovered workflows (or the named one) and settings, exiting 1 on failure. Builds and validates workflows, prints `WARN` (exit 0) for loops with no `limit` and no gate, probes round-1 step briefs for role/step files, instruction files, `soul`, skills, `models`, and launch stem collisions, checks the program of every command (helpers included) against `allowed-programs` and where it is looked up (`PATH`, or the path itself) without running it, and checks `prices`, `hooks`, and `limits`. When a dynamic step callback throws on the empty probe task, `lgtm check` checks static role items and skips missing-`models` validation per affected slot (unaffected slots in the same step are still checked). A workflow that uses a name of SDK v1 fails with an error naming it.
- `lgtm config [--task <id>]` — prints merged settings as YAML with a header comment listing the loaded layers in merge order, or per-layer validation errors.
- `lgtm config set [--task <id>] <key=value>... [-f file]...` — stores run or task values.
- `lgtm config unset [--task <id>] <key>... | --all` — removes stored run or task values.
- `lgtm limits [--task <id>]` — prints configured subscription windows prefixed with `ok`, `NEAR` (within 10 percentage points of limit), or `STOP` (limit reached or unread).
- `lgtm task create <id> --workflow <name> --reason <text> [--blocked-by <id>]... [--set key=value]... [-f file]...` — snapshots `<name>`, records `--reason`, and prints the task as YAML. Without `--blocked-by`, it enters the start step as `lgtm task advance` does; a refused program or a missing model creates no task. With one or more `--blocked-by <id>` flags, it verifies that every blocker exists and closes no dependency cycle, and creates the task unstarted (`kind: blocked`, with no step entered, no briefs, and no commands run) even when every named blocker has already reached an exit; `lgtm task advance <id>` starts it later.
- `lgtm task block <id> --blocked-by <id>...` — adds one or more blockers to a task that has not entered its start step yet (including one whose current blockers have all reached exits) and prints the updated task as YAML. Requires at least one `--blocked-by`, verifies that every blocker exists and closes no dependency cycle, refuses tasks that have already started or ended (naming the task's current step), and treats an already-present blocker as a no-op.
- `lgtm task show <id>` — prints the task at its current step from stored briefs (without re-running JS), resolving live `models`, `harnesses`, `limits`/`held`, and per-model `resume`. `worktree` is printed even before the directory exists; `answers` holds active non-superseded answer files by step; `helpers` have no `report` command because they reply to their parent role. A launch prints `slot`, `role`, `model`, `harness`, `soul`, `instructions` (an ordered list of `- text:` and `- file:` entries, files as absolute paths), `skills`, `attachments`, `commands` (the files with each command's output), `launch-instructions` (added with `addLaunchInstruction`, for the orchestrator, never in the brief), `resume` (`new` when the role has no kept agent in scope yet, otherwise the earlier brief to continue), `interactive`, `outcomes`, `brief`, `answer`, `report`, `attempt`, `status`, `outcome`, `reason`, `held`, and `helpers`; a helper prints the same performer fields and `brief`, `held`. A gate prints `kind: gate`, `instructions`, `attachments`, `commands`, and `outcomes`. `unfinished-commands` lists the commands of the step that gave no result, because they still run (the `error` names the `lgtm` process that runs them), were cut off with that process, or could not start, each with `file`, `program`, `args`, `cwd`, and `error`; an output written to `file` by hand takes the command off the list. `history` lists the ended visits with `step`, `round`, and `outcome`; one that `lgtm task move` ended has the outcome `moved` with `to` and `reason`. A blocked task prints `kind: blocked` with no `step`, `round`, `worktree`, or `launches`. Whenever a task has blockers, whether it is blocked, running, or ended, `blocked-by` lists each blocker with `task`, `step` (omitted when that blocker has not started yet), and `ended` (`true` once the blocker has reached any exit, `false` otherwise).
- `lgtm task list` — prints every task of the run as YAML, sorted by ID. Unstarted tasks print `kind: blocked` with no `step` or `round`, and any task with blockers prints `blocked-by` as a sorted list of blocker IDs.
- `lgtm task report <id> <slot> <outcome> --file <path> [--model <model>] [--attach <file>]... [--reason <text>] [--workflow <name>]` — validates `<outcome>` against the slot's declared outcomes (or `CANNOT` with `--reason`, or `rerouted` with an existing `--workflow`), copies `--file` and `--attach` files into `.lgtm/tasks/<id>/<step>/<round>[.<attempt>]-<slot>[-<model>].md` (and sibling attachments folder), records the report with `actor = agent` (so agent calls never trigger orchestrator hook warnings or misclassify sessions), and prints the recorded summary as YAML. Refuses empty files and duplicate reports before `task relaunch`.
- `lgtm task relaunch <id> <slot> [--model <model>]` — supersedes the launch's current report, opens the next attempt with `<round>.<attempt>` brief and answer paths, and prints the new launch as YAML.
- `lgtm task advance <id> [event] [--workflow <name>]` — advances `<id>` on its snapshotted workflow. On a blocked task, takes no event and no `--workflow`, refuses with the unfinished blockers and their states if any blocker has not reached an exit, and otherwise enters the start step. At an agent step, takes no event and verifies every live launch reported a non-`CANNOT` outcome; at a gate, takes the owner's decision as the declared `<event>` (plus `--workflow` on `rerouted`). Evaluates transitions in declaration order, computes the next step's briefs, puts the task on that step, then runs the commands of the step (each distinct program and argument list once, across all briefs and helpers of the step), and prints the result as YAML. A step that cannot work is not entered: a role without a model, launch names that collide, a program outside `allowed-programs` or not found (the error names the `PATH` directories or the absolute path searched) leave the task unstarted or on its previous step with nothing run. A command that could not run leaves the task on the new step, is listed under `unfinished-commands` and named on stderr, and the commands after it still run; `lgtm` never runs it again. A non-zero exit code of a command is data in its output file, not a failure. At a `rerouted` exit, prints `reroute` with the target workflow and active answers.
- `lgtm task move <id> <step> --reason <text> [--confirm <code>]` — puts `<id>` on `<step>`, any agent step, gate, or exit of its workflow except `rerouted`, forward or back, past transitions, loop limits, and gates. It is for a task that stands on the wrong step; the ordinary way on is `lgtm task advance`. Without the right `--confirm` it changes nothing, exits 1, and prints the code; the same call with `--confirm <code>` moves the task. A code holds for one task, visit, and target step. The left visit stays in `history` with the outcome `moved` and the reason, its reports stay, and loop counts stay as they are. The step is entered as with `lgtm task advance`. Refuses a task that has not started (start it with `lgtm task advance`) or has ended (create a new one).
- `lgtm task delete <id>` — deletes an unstarted blocked task or an untouched task (still at its start step with no history), its task values, and `.lgtm/tasks/<id>/`. Refuses to delete a task that blocks another task, naming every dependent task. Loads no settings so a task with broken values can be deleted.
- `lgtm hook <driver>` — records a harness hook event from stdin (`claude`, `codex`, `antigravity`). On `UserPromptSubmit` in an orchestrator session, emits near-limit warnings as `additionalContext`.
- `lgtm report [--open]` — ingests session journals and serves an HTML report of time, tokens, cache, cost, and owner waiting by task (including `workflow` and `reason`), role, model, harness, and session.

## Platform paths

| File | Linux | macOS | Windows |
|---|---|---|---|
| personal settings | `~/.lgtm/lgtm.yaml` | `~/.lgtm/lgtm.yaml` | `%USERPROFILE%\.lgtm\lgtm.yaml` |
| personal workflows | `~/.lgtm/workflows/` | `~/.lgtm/workflows/` | `%USERPROFILE%\.lgtm\workflows\` |
| database | `$XDG_DATA_HOME/lgtm/lgtm.db` (`~/.local/share/lgtm/lgtm.db`) | as on Linux | `$XDG_DATA_HOME\lgtm\lgtm.db` when set, else `%LocalAppData%\lgtm\lgtm.db` |
| price list cache | `$XDG_CACHE_HOME/lgtm/prices.json` (`~/.cache/lgtm/prices.json`) | `~/Library/Caches/lgtm/prices.json` | `%LocalAppData%\lgtm\prices.json` |

## YAML settings keys

| Key | Meaning |
|---|---|
| `skill-dirs` | directories where harnesses and `lgtm` look up skills (`<name>/SKILL.md`) and bare role/step/soul files under `lgtm/`. Relative paths resolve from `<repo>`; `~/` expands from home |
| `models` | map of selector to non-empty list of models (no duplicates per selector). A model is its name, or `{model: <name>, effort: <effort>}` with the reasoning effort by the harness's own name; without `effort` the model works at the harness's default. One model at two efforts is two models of the list. Resolved in specificity order: `<workflow>/<step>/<slot>` > `<workflow>/<step>/<role>` > `<step>/<slot>` > `<step>/<role>` > `<role>` > `default`. When a list has two or more models, each model runs as a separate launch, named by the model and its effort (`<name> <effort>`) in file names and `--model`; that name must be a valid path segment not ending in `.md`. Read live on every command |
| `harnesses` | map of selector to harness driver (`claude`, `codex`, `antigravity`), resolved in the same specificity order as `models`, `default` included. Sets the harness of every launch and helper, so `limits` hold it by that harness; a launch with no match runs in the orchestrator's harness. Read live |
| `soul` | orchestrator's `SOUL.md` file (voice and language with the owner). Optional. Resolved as an absolute/`~` path, a path in `<repo>`, or a file under `lgtm/` in `skill-dirs` (such as `SOUL.md`). Individual roles can attach their own soul in workflow JS with `setSoul(path)` |
| `hooks` | list of harness drivers (`claude`, `codex`, `antigravity`) that send `lgtm hook` events; `lgtm report` counts their sessions and `lgtm check` verifies their hook events |
| `limits.<harness>.<window>` | percentage (`0 < n <= 100`) of a harness subscription window (`five_hour`, `seven_day`, or whatever `lgtm limits` names) at which launches on that harness appear under `held` until reset. From 10 percentage points below, the orchestrator's prompt hook emits a warning. Read live |
| `prices` | required; LiteLLM model price list as an `https` URL (cached at most once a day) or local file path. Empty is refused |
| `allowed-programs` | list of non-empty executable names that the `addCommand` entries of workflow briefs are permitted to run; matches executable names only and passes workflow arguments through, so approving an interpreter approves scripts it runs. Accepted only in personal (`~/.lgtm/lgtm.yaml`) and untracked local (`<repo>/lgtm.local.yaml`) settings; refused in `<repo>/lgtm.yaml`, a git-tracked `<repo>/lgtm.local.yaml`, and stored values. Read live |
