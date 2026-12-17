# LGTM settings

| Order | Path | Holds |
|---|---|---|
| 1 | the personal file, `~/.config/lgtm/lgtm.yaml` on Linux | what one person uses in every repository: their models, hooks, limits, harnesses, skills, tools, habits |
| 2 | `<repo>/lgtm.yaml` | what works on any machine with LGTM installed and what the repository's development needs: the pipeline, the definition of every role it seats and of their helpers, `worktree`, `prices`, tools the build and tests run; in git |
| 3 | `<repo>/lgtm.local.yaml` | what one person uses in this repository: models, hooks, limits, harnesses, their own skills and tools; kept out of git |

`<repo>` is the run's directory, the repository's main tree, also when the working directory is in a linked worktree, so a branch's edits to `lgtm.yaml` take effect after the merge. Outside git, `<repo>` and the run's directory are the nearest of the working directory and its parents that holds `lgtm.yaml`, `lgtm.local.yaml` or `.lgtm/`, or the working directory itself when none does. These are the files a run keeps where it was set up and started, so an agent working in a subdirectory belongs to the same run, and a directory nobody set up gets a run of its own by `lgtm run start` there.

`lgtm` is in git where the directory or a parent holds `.git`, and finds the repository from that directory, not from `GIT_DIR` and the like. The main tree is the one the repository's `config` file names, includes too: `core.worktree` when set, otherwise the directory whose `.git` is the repository's git directory or a `gitdir:` file naming it.

- **Supported:** a checkout and its linked worktrees, a submodule, which has a run of its own, a checkout with a separate git directory, and a bare repository whose parent directory holds a `.git` naming it, with worktrees beside it. There the run and its `lgtm.yaml` are in that parent directory, which is not a checkout.
- **Refused:** a linked worktree of a bare repository with no such parent, a linked worktree whose repository names no main tree, and a linked worktree of a repository that keeps `core.worktree` in `config.worktree` (`extensions.worktreeConfig`, which `git sparse-checkout` turns on in a submodule).
- **Taken as outside git:** a bare repository with no `.git` naming it, and a main tree named by `core.worktree` that holds no `.git`.

The settings are one set of keys, filled from these layers in order: the three files, the run values, and the task values. Before merging, `lgtm` checks each layer strictly against the settings' type by itself, so an unknown key or wrong value is refused even where a later layer replaces it. Keys are case-sensitive. Layers merge in order: maps merge key by key, a list or a value replaces the one before it whole, and `null` removes the key. The pipeline is the exception: the last layer that sets `pipeline` gives it whole, so a repository's pipeline does not build on the personal one. The repository's file lies over the personal file, so a key it sets, such as a role's `skills` or `helpers`, `worktree` or `prices`, is changed for one person in the local file. When none of the three files exists, `lgtm` refuses with `no settings: none of <paths> exists; invoke the setup-lgtm skill to write one`. When the merged settings hold no pipeline, or a later layer hides it with `pipeline: null`, `lgtm` refuses with `no pipeline in the settings; invoke the setup-lgtm skill to write one`.

The reference `lgtm.yaml` sits next to this file in an installed skill, and in LGTM's own repository in its root. A local file over the reference sets what belongs to one person or one machine:

```yaml
skill-dirs: [~/.claude/skills, .claude/skills]
models: [sonnet high]
prices: ~/prices/litellm.json
hooks: [claude, codex]
worktree: ../worktrees/{id}

limits:
  claude: {five_hour: 90, seven_day: 95}
  codex: {seven_day: 90}

orchestrator:
  skills: [leading-our-runs]
  soul: ~/.config/lgtm/SOUL.md

roles:
  architect:
    models: [opus high]
  developer:
    skills: [our-code-style]
    helpers: [writer, check-runner]
  check-runner:
    file: ~/.config/lgtm/roles/running-checks.md
    models: [haiku]
    description: runs the tests and the linters and reports only what failed
  security-check:
    models: [opus high, sonnet high]
    description: two runs find more than one
  reviewer-task:
    command: codex exec "Follow the brief at {brief}"
    harness: codex
    description: a second model family judges the code

tools:
  gh:
    for: [all]
    purpose: the task tracker and pull requests
    check: gh auth status
```

The run values and the task values are kept in the database. `lgtm config set` stores run values, or task values with `--task <ID>`; `lgtm task create <ID>` takes a task's first values with `--set` and `-f`, and creates no task when they do not load. Values are given as `-f <file>` settings files and `<key>=<value>` pairs with a dotted key path and a YAML value, both repeatable. `-f` files apply first, then the pairs, each in the order given: a `-f` file merges into the stored values with its `pipeline` whole, while a pair sets its key whole and replaces whatever the stored values held under it. A pair under `pipeline` such as `pipeline.initial=…` is refused because the pipeline is set whole by `pipeline=…` or `-f`.

```
lgtm config set 'roles.architect.models=[opus high]'
lgtm task create T-1 --set limits.claude.seven_day=80 -f fast-lane.yaml
lgtm config set --task T-1 limits.claude.five_hour=90
lgtm config unset --task T-1 limits.claude.seven_day
```

Every later `lgtm` call and hook uses the stored values. `<key>=null` stores a null that hides the key of the layers below. `lgtm config unset <key>…` removes stored keys so the layer below shows again, and `lgtm config unset --all` removes the whole layer.

`lgtm config set` and `lgtm config unset` check a change before they store it. `config set` checks each `-f` file and each pair against the settings' type by itself before applying any of them, so a key or value the settings do not have is refused even when the run or task does not load, and every bad file and pair of one call is named together. A change is also refused when the run or a task loads before it and would not after it, and the refusal names which: `the run would no longer load: …` or `task T-5 would no longer load: …`. A task without values of its own stands with the run. Stored values that stopped loading after a settings file changed block no change and are repaired by the same commands: `config unset` of the key, `config unset --all`, or a `config set` that makes them load. A change whose files and pairs fit the settings is stored even when it leaves a broken run or task still broken, so run `lgtm check`, or `lgtm config --task <ID>` for a task, to see what is still wrong.

A command either reads or changes state. `run start`, `task create`, `task advance`, `task delete`, `config set` and `config unset` change it. Reads change no state: `config`, `check`, `pipeline`, `limits`, `task show`, `task list` and `report` refresh at most their caches of the harnesses' journals and subscription windows, and in a directory without a run they answer from an empty state. `lgtm hook` and `lgtm task write` stand outside the rule: the harness runs `lgtm hook` to record its sessions, and a role runs `lgtm task write` to write its answer under the run's main tree without changing domain state or recording a call. A task ID must be non-empty, must not begin with `-`, and must be one path segment: not `.` or `..`, with no `/` or `\`, local by Go's `filepath.IsLocal` (which also refuses `:` and reserved device names on Windows), and with no `"`, `'`, `` ` `` or newline. Every command that takes a task ID refuses an empty one with `the task ID is empty`, refuses one that fails this rule, and, except for `task create`, refuses one that has no task with `task <ID> does not exist`. Step names, seated role and helper names, and the models of a role with two or more models follow the same rule. `briefs` and `task.md` are reserved step names because a task's briefs folder and task file live beside its step folders. Settings are also refused when a launch name `<role>[-<model>]` reads as another role's, such as a role `reviewer` with models `[opus, sonnet]` beside a role `reviewer-opus`, and when a role lists a model twice, a step lists a role twice, or a launch name ends in `.md`. Every refusal or failed check exits 1.

- `lgtm run start` starts the run of the directory and prints its directory as YAML. Run again, it keeps the run, its values and its tasks. Until it runs, `lgtm hook` records nothing, `lgtm check` says the run is not started, and every other command that changes state refuses with `no run: lgtm run start`.
- `lgtm config [--task <ID>]` prints the merged settings, or the problems per layer with their paths. `sources` names, for every setting, the file, `run` or `task <ID>` that set it.
- `lgtm check` tells whether the pipeline can start and exits 1 on a failed check: every role's file and skills, every step's `meta.file`, and the orchestrator's soul when set are found, every command role's program is on `PATH`, every tool's `check` passes, the `prices` list loads, every harness in `hooks` sends `lgtm hook` events whose session journals give requests, and every window `limits` names is read from its harness.
- `lgtm pipeline [--task <ID>]` draws the pipeline as a Mermaid flowchart: a group of steps is a box, the way of a task that passes every step is bold, a limited transition is dotted and says `≤ n`, the comments list every limit with the loops it caps; with a task, its step and how often it took each limited transition.
- `lgtm task create` and `lgtm task advance` keep the step of every task in the database, with the time it entered and left each step.
- `lgtm task show <ID>` prints the task at its current step as YAML, in the form `task create` and `task advance` print. Where the output alone does not show a value's meaning: `worktree` is printed before the tree exists so that it is made there; `answers` holds every answer of the task by step, oldest round first; a launch's `answer` is the path this round's `write` writes, and a helper has no `write` because it answers to its role; `history` holds the steps the task ended, oldest first, where `commit` is the full commit of the working tree when a step on the branch ended and is left out for other steps, when git could not read `HEAD` at a step that did not end with `PASS`, outside git, and in history stored before LGTM recorded it. `lgtm task list` prints every task as YAML, sorted by ID, and `[]` with no run. `lgtm task delete <ID>` deletes a task that still stands at the step it was created at, with no outcome, together with its task values and its folder `.lgtm/tasks/<ID>/`. It removes the task's folder before the database rows commit; if the removal fails, the task stays and the command can be repeated, and files already removed stay removed. A task with history ends by the events of its pipeline. It loads no settings, so a task whose values no longer load can be deleted.
- `lgtm task write <ID> <role> [--model <model>] [--attach <file>]…` reads a role's answer from stdin, writes it to `.lgtm/tasks/<ID>/<step>/<round>-<role>[-<model>].md` under the run's main tree (with `-<model>` only when the role lists two or more models), replaces the attachments folder `.lgtm/tasks/<ID>/<step>/<round>-<role>[-<model>]/` beside the answer with the `--attach` files (leaving no folder when no `--attach` is given), and prints the answer's path. It loads settings from the run's main tree, not from a linked worktree it runs in, and writes no domain state or call record. Within the current round, a repeat call overwrites the answer file and replaces its attachments folder. Before writing anything, it refuses an unknown task, a role not seated at the task's current step, a missing or invalid `--model`, empty stdin, an unreadable or invalid attachment, or two attachments with the same base name.
- Outside git a task goes up to the first step with `branch`. Such a step works on the task's branch and its diff, so `lgtm task create` and `lgtm task advance` refuse to enter it and say so; after `git init` in the run's directory the task goes on.
- In git, `lgtm task create` and `lgtm task advance` enter a step with `branch` only when the task has `branch` pinned and the working tree at `worktree` stands on that branch. A task with no branch is refused with the path of the tree and the command that pins it: `lgtm config set --task <ID> branch=<name>`, or `lgtm task create <ID> --set branch=<name>` when the task would start at such a step. A path that git does not take as the top of a working tree, an empty or stray `.git` included, is refused with the path, a tree of another repository with the repository it belongs to and the run's, and a tree on another branch or on a detached `HEAD` with what it stands on and the pinned branch. `task advance` refuses `PASS` by the rule of `on.<EVENT>`.
- `lgtm hook <driver>` records a hook event of a harness session in a directory with a run; `lgtm report` reads the sessions' journals into the same database.
- `lgtm limits` prints the subscription windows `limits` names against their limits. The hooks read the windows from the harnesses themselves, at most once a minute.

| File | Linux | macOS | Windows |
|---|---|---|---|
| personal settings | `$XDG_CONFIG_HOME/lgtm/lgtm.yaml` (`~/.config/lgtm/lgtm.yaml`) | `~/Library/Application Support/lgtm/lgtm.yaml` | `%AppData%\lgtm\lgtm.yaml` |
| database | `$XDG_DATA_HOME/lgtm/lgtm.db` (`~/.local/share/lgtm/lgtm.db`) | as on Linux | `$XDG_DATA_HOME\lgtm\lgtm.db` when set, else `%LocalAppData%\lgtm\lgtm.db` |
| price list cache | `$XDG_CACHE_HOME/lgtm/prices.json` (`~/.cache/lgtm/prices.json`) | `~/Library/Caches/lgtm/prices.json` | `%LocalAppData%\lgtm\prices.json` |

These are the directories of Go's `os.UserConfigDir` and `os.UserCacheDir`; the database goes where the XDG data directory or Windows' local application data is, the convention of `gh` and other Go CLIs. Harnesses keep their session journals where they do on that system, `%USERPROFILE%\.claude\projects` for Claude Code on Windows; `lgtm hook` takes the path from the hook event.

| Key | Meaning |
|---|---|
| `skill-dirs` | the directories the harness reads skills from; role files and skills are looked up there |
| `models` | the models of every agent role that names none |
| `branch` | the name of the task's branch, on which the steps with `meta.branch` work; optional, empty until set. A task's value: the preparation step pins it with `lgtm config set --task <ID> branch=<name>`, or `lgtm task create <ID> --set branch=<name>` gives it when it is known beforehand. `branch: main` with `worktree: .` in a file has every task work straight on `main` in the run's checkout, one task at a time. `lgtm` has no naming rule and takes the name it is given |
| `worktree` | required; the path of a task's working tree: `{id}` is the task ID, a relative path is taken from the run's directory, `~/` from home. The reference sets `.lgtm/worktrees/{id}`. `.` is the run's own checkout, for an owner who runs one task at a time. Empty is refused. A path under `.lgtm/tasks/` is outside the contract: `task delete` removes that folder |
| `pipeline` | required, given whole; the pipeline as a state machine in the shape of an [XState machine config](https://stately.ai/docs/machines): `initial`, `states`, and for each state `on`, `meta` and `type`. A pipeline with a step that sets `meta.branch` needs a step before it that creates and pins the task's branch, or every task is created with its branch, as the `branch` row says. The reference `lgtm.yaml` shows a complete workflow |
| `pipeline.initial` | the state a new task enters |
| `pipeline.states.<group>.states`, `.initial` | a group of steps, drawn as a box: entering the group enters its `initial`. A transition leads to a state of the same group; the group is left through its `type: final` states, and the group's `on`, keyed by their names, says where each leads. Its `meta.branch` holds for every step inside. Groups nest; every state's name is unique in the pipeline |
| `pipeline.states.<step>.meta.roles` | the roles that work at the step, as a list; they all start in parallel |
| `pipeline.states.<step>.meta.file` | step-specific instructions file passed to the step's roles alongside their role file; resolved like `roles.<name>.file` and printed under `file` by `lgtm task create`, `task show` and `task advance` |
| `pipeline.states.<step>.meta.by` | who works at a step without roles: `owner` — the orchestrator brings the owner the decision; `orchestrator` — the orchestrator does it |
| `pipeline.states.<step>.meta.branch` | `true`: the step works on the task's branch, the one `branch` names, and needs a git repository, the branch pinned and the working tree at `worktree` on it. When the step ends, `lgtm task advance` records the commit of that tree in the task's `history` |
| `pipeline.states.<step>.on.<EVENT>` | where the event leads: a state, `{target, guard}`, or a list of them tried in order, the first whose guard holds taken. Events are the verdicts of the roles' answers: `DONE`, `PASS`, `NEEDS_FIX`, `FIX`, `FIX_TESTS`, `REDESIGN`, `FAIL`. `PASS` is the one event `lgtm` gives a meaning: the step verified the commit the task's branch stands at. At a step with `meta.branch`, `lgtm task advance` refuses `PASS` when the nearest earlier step on the branch ended with `PASS` on another commit; steps off the branch are passed over, and when that step ended with another event nothing is compared. So a step that edits the branch ends with `DONE`, and a step after it verifies. The rule goes by the event's name: a verdict under another name, such as `APPROVED`, verifies no commit |
| `guard: {type: limit, params: {max: <n>}}` | the transition is taken while the task has taken it fewer than `n` times since the owner last decided at a `by: owner` step; after it comes the transition taken once the limit runs out, as a rule to a step of the owner. Every loop of the pipeline passes a limit or a step of the owner; a step of the owner takes no limit |
| `pipeline.states.<step>.type` | `final` for a terminal state of the pipeline, or, inside a group, a way out of that group, named in its group only |
| `roles.<name>` | required for every role seated in `pipeline` or named in `helpers`; defines a role under any name. The roles of the `lgtm` skill are defined in the reference `lgtm.yaml` |
| `roles.<name>.file` | the role's instructions: an absolute or `~` path, a path in the repository, or a file of the `lgtm` skill. `lgtm task show` prints it as an absolute path |
| `roles.<name>.assignment` | what tells this role apart from others sharing its file: a reviewer's pass, security's assessment or check |
| `roles.<name>.models` | the role is a child agent of the orchestrator's harness; each entry is a model as the harness names it, one run on each. Without it the role takes the top-level `models` |
| `roles.<name>.command` | the role is a command, such as a review tool or another harness's CLI, whose output is the role's answer. `{brief}` is the launch's brief path, `{task}` is the task file (`task-file`), `{design}` is the newest answer of `design`, `{worktree}` is the task's working tree from the `worktree` key, and `{target}` is the target branch |
| `roles.<name>.harness` | the harness a command role runs in, by the drivers of `lgtm hook --help`: its subscription is the one the role spends. A role with `models` spends the orchestrator's |
| `roles.<name>.skills` | skills the agent loads before starting; an entry may carry arguments after the skill name (for example `ponytail ultra`), and `lgtm check` looks up the first word |
| `roles.<name>.helpers` | roles this role hands parts of its work to while it works, as a list; every helper must be defined under `roles`, and needs no seat in `pipeline` |
| `tools.<name>` | a tool mandatory for the roles in `for` (roles, `orchestrator`, or `all` for every agent role); `check` is a shell command that exits 0 when the tool is ready, run by the POSIX shell built into `lgtm` the same way on every system, Windows included; `skill` is the skill that teaches it. `lgtm config` lists under each role and `orchestrator` the tools whose `for` names it and adds their skills to its `skills`; a layer that sets such a `tools` list is refused as an unknown key |
| `orchestrator.skills` | skills the orchestrator loads: how the owner wants the run led — branches, limits, what goes into the tracker |
| `orchestrator.soul` | how the orchestrator speaks with the owner, a SOUL.md: its voice, language and wording. Optional; none unless set. Found the way `roles.<name>.file` is; `SOUL.md` is the one of the `lgtm` skill |
| `hooks` | the harnesses that send `lgtm hook` events, by the drivers of `lgtm hook --help`; `lgtm report` counts only their sessions, and `lgtm check` checks their events |
| `limits.<harness>.<window>` | the percent of a subscription window at which roles on the harness stop: `lgtm task create`, `task show` and `task advance` print them under `held` until the window resets. From 10 percent below, the orchestrator's prompt hook tells it of the window. Windows: `five_hour`, `seven_day`, and what `lgtm limits` names |
| `prices` | required; the LiteLLM price list the report prices requests by: an `https` URL, downloaded at most once a day into the user's cache directory, or a file. The reference sets LiteLLM's URL (`https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`). Empty is refused |
| `description` | on any role or tool: what it is for, in its author's words |
