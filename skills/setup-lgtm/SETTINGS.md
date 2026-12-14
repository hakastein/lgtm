# LGTM settings

| Order | Path | Holds |
|---|---|---|
| 1 | the personal file, `~/.config/lgtm/lgtm.yaml` on Linux | what one person uses in every repository: their models, hooks, limits, harnesses, skills, tools, habits |
| 2 | `<repo>/lgtm.yaml` | what works on any machine with LGTM installed and what the repository's development needs: the workflows, roles whose files and skills come with LGTM or the repository, tools the build and tests run; in git |
| 3 | `<repo>/lgtm.local.yaml` | what one person uses in this repository: models, hooks, limits, harnesses, their own skills and tools; kept out of git |

`<repo>` is the work tree the working directory is in. Outside git it is the run's directory: the nearest of the working directory and its parents that holds `lgtm.yaml`, `lgtm.local.yaml` or `.lgtm/`, or the working directory itself when none does. These are the files a run keeps where it was set up and started, so an agent working in a subdirectory belongs to the same run, and a directory nobody set up starts a run of its own.

The settings are one set of keys, filled from these layers, each over the ones before it: the built-in roles and workflows, the three files, then the settings given to `lgtm check` for the run, then those given to `lgtm task <ID>` for the task. Maps merge key by key, a list or a value replaces, `null` removes a key. Keys are exact: a key the settings do not have, `Models` for `models` included, is refused with its path. Names of roles, tools, workflows and the like stay as written. Workflows are the exception: the last layer that sets a workflow gives it whole, so a repository's workflow does not build on the personal one; `workflows.<name>: null` removes it.

`lgtm check` and `lgtm task <ID>` take settings like the files hold: `-f <file>` a settings file, `--set <key>=<value>` one key as a dotted path with a YAML value, both repeatable and applied in order. `--set` replaces the value at its key whole. A longer key inside a workflow, such as `workflows.task.initial`, merges into the workflow the same values hold, the run's or the task's. A layer that names a workflow gives it whole, so `lgtm` refuses values that do not hold that workflow whole, with `workflows.task.states: is required`; give the workflow whole with `-f` first. Refused values are not stored.

```
lgtm check --set 'roles.architect.models=[opus high]'
lgtm task T-1 --set limits.claude.seven_day=80 -f fast-lane.yaml
```

Settings given this way stay with the run or the task: every later `lgtm` call and hook uses them, a later `-f` or `--set` applies over them, and `--reset-values` drops them.

- `lgtm config [--task <ID>]` prints the merged settings, or what is wrong with them: a line `<path>: <message>` under `settings:` for each problem, ending in `(from <source>)` when a layer set it. `sources` names, for every setting that is not built in, the file, `run` or `task <ID>` that set it.
- `lgtm check` tells whether the run can start and exits 1 on a failed check: every role's file and skills and the orchestrator's soul are found, every command role's program is on `PATH`, every tool's `check` passes, the `prices` list loads, every harness in `hooks` sends `lgtm hook` events whose session journals give requests, and every window `limits` names is read from its harness. It names the run's directory and the orchestrator's soul.
- `lgtm workflow [<name>] [--task <ID>]` draws every workflow of the settings, or the one named, as a Mermaid flowchart under a `## <name>` heading: a group of steps is a box, the way of a task that passes every step is bold, a limited transition is dotted and says `≤ n`, the comments list every limit with the loops it caps; with a task, the task's workflow with its step and how often it took each limited transition.
- `lgtm task`, `lgtm advance` and `lgtm status` keep the step of every task, with the time it entered and left each step, in the database, one run per directory: a repository's main tree, so a linked worktree belongs to the run of its main tree, or outside git the run's directory.
- Outside git a task goes up to the first step with `branch`. Such a step works on the task's branch and its diff, so `lgtm task` and `lgtm advance` refuse to enter it and say so; after `git init` in the run's directory the task goes on.
- `lgtm hook <driver>` records a hook event of a harness session in a directory with a run; `lgtm report` reads the sessions' journals into the same database.
- `lgtm limits` prints the subscription windows `limits` names against their limits. The hooks read the windows from the harnesses themselves, at most once a minute.

| File | Linux | macOS | Windows |
|---|---|---|---|
| personal settings | `$XDG_CONFIG_HOME/lgtm/lgtm.yaml` (`~/.config/lgtm/lgtm.yaml`) | `~/Library/Application Support/lgtm/lgtm.yaml` | `%AppData%\lgtm\lgtm.yaml` |
| database | `$XDG_DATA_HOME/lgtm/lgtm.db` (`~/.local/share/lgtm/lgtm.db`) | as on Linux | `$XDG_DATA_HOME\lgtm\lgtm.db` when set, else `%LocalAppData%\lgtm\lgtm.db` |
| price list cache | `$XDG_CACHE_HOME/lgtm/prices.json` (`~/.cache/lgtm/prices.json`) | `~/Library/Caches/lgtm/prices.json` | `%LocalAppData%\lgtm\prices.json` |

These are the directories of Go's `os.UserConfigDir` and `os.UserCacheDir`; the database goes where the XDG data directory or Windows' local application data is, the convention of `gh` and other Go CLIs. Harnesses keep their session journals where they do on that system, `%USERPROFILE%\.claude\projects` for Claude Code on Windows; `lgtm hook` takes the path from the hook event.

A complete file is [lgtm.example.yaml](lgtm.example.yaml).

| Key | Meaning |
|---|---|
| `skill-dirs` | the directories the harness reads skills from; role files and skills are looked up there |
| `models` | the models of every agent role that names none |
| `workflow` | the workflow a task goes through, by its name in `workflows`; built in `task`. `lgtm config` refuses a name that `workflows` lacks |
| `workflows` | the workflows a task can go through, by name; `lgtm workflow` draws them. Built in: `task` |
| `workflows.<name>` | a workflow: a state machine in the shape of an [XState machine config](https://stately.ai/docs/machines), with `initial`, `states`, and for each state `on`, `meta` and `type`. `null` removes it. The name is letters and digits, starting with a letter |
| `workflows.<name>.initial` | the state a new task enters |
| `workflows.<name>.states.<group>.states`, `.initial` | a group of steps, drawn as a box: entering the group enters its `initial`. A transition leads to a state of the same group; the group is left through its `type: final` states, and the group's `on`, keyed by their names, says where each leads. Its `meta.branch` holds for every step inside. Groups nest; every state's name is unique in the workflow |
| `workflows.<name>.states.<step>.meta.roles` | the roles that work at the step, as a list; they all start in parallel |
| `workflows.<name>.states.<step>.meta.by` | who works at a step without roles: `owner` — the orchestrator brings the owner the decision; `orchestrator` — the orchestrator does it |
| `workflows.<name>.states.<step>.meta.branch` | `true`: the step works on the task's branch and needs a git repository |
| `workflows.<name>.states.<step>.on.<EVENT>` | where the event leads: a state, `{target, guard}`, or a list of them tried in order, the first whose guard holds taken. Events are the verdicts of the roles' answers: `DONE`, `PASS`, `NEEDS_FIX`, `FAIL` |
| `guard: {type: limit, params: {max: <n>}}` | the transition is taken while the task has taken it fewer than `n` times since the owner last decided at a `by: owner` step; after it comes the transition taken once the limit runs out, as a rule to a step of the owner. Every loop of a workflow passes a limit or a step of the owner; a step of the owner takes no limit |
| `workflows.<name>.states.<step>.type` | `final` for a state a task ends at: built in, `done`, `rejected` and `abandoned`; inside a group, a way out of it, named in its group only |
| `roles.<name>` | what a role is, under any name. Built in: `architect`, `lead`, `security-assessment`, `developer`, `reviewer-task`, `reviewer-tests`, `security-check`, `architect-check`, `writer`, `qa` |
| `roles.<name>.file` | the role's instructions: an absolute or `~` path, a path in the repository, or a file of the `lgtm` skill. `lgtm task` prints it as an absolute path |
| `roles.<name>.assignment` | what tells this role apart from others sharing its file: a reviewer's pass, security's assessment or check |
| `roles.<name>.models` | the role is a child agent of the orchestrator's harness; each entry is a model as the harness names it, one run on each. Without it the role takes the top-level `models` |
| `roles.<name>.command` | the role is a command — a review tool, another harness's CLI — and its output is the role's answer. `{brief}`, `{task}`, `{design}`, `{diff}` are file paths, `{worktree}` the task's working tree, `{target}` the target branch |
| `roles.<name>.harness` | the harness a command role runs in, by the drivers of `lgtm hook --help`: its subscription is the one the role spends. A role with `models` spends the orchestrator's |
| `roles.<name>.skills` | skills the agent loads before starting |
| `roles.<name>.helpers` | roles this role hands parts of its work to while it works, as a list; a helper needs no seat in a workflow. Built in: the `developer`'s helper is the `writer` |
| `tools.<name>` | a tool mandatory for the roles in `for` (roles, `orchestrator`, or `all` for every agent role); `check` is a shell command that exits 0 when the tool is ready, run by the POSIX shell built into `lgtm` the same way on every system, Windows included; `skill` is the skill that teaches it. `lgtm config` lists each role's tools under the role and adds their skills to the role's |
| `orchestrator.skills` | skills the orchestrator loads: how the owner wants the run led — branches, limits, what goes into the tracker |
| `orchestrator.soul` | how the orchestrator speaks with the owner, a SOUL.md: its voice, language and wording. Found the way `roles.<name>.file` is; the `SOUL.md` of the `lgtm` skill unless set |
| `hooks` | the harnesses that send `lgtm hook` events, by the drivers of `lgtm hook --help`; `lgtm report` counts only their sessions, and `lgtm check` checks their events |
| `limits.<harness>.<window>` | the percent of a subscription window at which roles on the harness stop: `lgtm task` and `lgtm advance` print them under `held` until the window resets. From 10 percent below, the orchestrator's prompt hook tells it of the window. Windows: `five_hour`, `seven_day`, and what `lgtm limits` names |
| `prices` | the LiteLLM price list the report prices requests by: an `https` URL, downloaded at most once a day into the user's cache directory, or a file. LiteLLM's own list unless set |
| `description` | on any role or tool: what it is for, in its author's words |
