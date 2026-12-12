# lgtm settings

| Order | Path | Holds |
|---|---|---|
| 1 | `~/.config/lgtm/lgtm.yaml` | what one person uses in every repository: their models, tools, habits |
| 2 | `<repo>/lgtm.yaml` | what the team agreed for this repository; in git |
| 3 | `<repo>/lgtm.local.yaml` | where one person departs from the team in this repository; kept out of git |

Each file is a JSON Merge Patch (RFC 7396) over the ones before it, and the first over the built-in roles and pipeline: maps merge key by key, a list or a value replaces, `null` removes a key.

- `lgtm config` prints the merged settings, or what is wrong with them. `overridden` names the repository's entries the local file replaces or removes.
- `lgtm check` tells whether the pipeline can start and exits 1 on a failed check: every role's file and skills are found, every command role's program is on `PATH`, every tool's `check` passes, the `prices` list loads, and every harness in `hooks` sends `lgtm hook` events whose session journals give requests.
- `lgtm task`, `lgtm advance` and `lgtm status` keep the step of every task, with the time it entered and left each step, in the database `$XDG_DATA_HOME/lgtm/lgtm.db` (`~/.local/share/lgtm/lgtm.db`), one run per repository; a linked worktree belongs to the run of its main tree.
- `lgtm hook <driver>` records a hook event of a harness session in a repository with a run; `lgtm report` reads the sessions' journals into the same database.

A complete file is [lgtm.example.yaml](lgtm.example.yaml).

| Key | Meaning |
|---|---|
| `skill-dirs` | the directories the harness reads skills from; role files and skills are looked up there |
| `models` | the models of every agent role that names none |
| `pipeline.<step>` | the roles that work at the step, as a list; the steps are `design`, `design-review`, `development`, `review`, `qa`. an empty list skips the step |
| `roles.<name>` | what a role is, under any name. Built in: `architect`, `lead`, `security-assessment`, `developer`, `reviewer-task`, `reviewer-tests`, `security-check`, `architect-check`, `writer`, `qa` |
| `roles.<name>.file` | the role's instructions: an absolute or `~` path, a path in the repository, or a file of the `lgtm` skill. `lgtm task` prints it as an absolute path |
| `roles.<name>.assignment` | what tells this role apart from others sharing its file: a reviewer's pass, security's assessment or check |
| `roles.<name>.models` | the role is a child agent of the orchestrator's harness; each entry is a model as the harness names it, one run on each. Without it the role takes the top-level `models` |
| `roles.<name>.command` | the role is a command — a review tool, another harness's CLI — and its output is the role's answer. `{brief}`, `{task}`, `{design}`, `{diff}` are file paths, `{worktree}` the task's working tree, `{target}` the target branch |
| `roles.<name>.skills` | skills the agent loads before starting |
| `roles.<name>.helpers` | roles this role hands parts of its work to while it works, as a list; a helper needs no seat in `pipeline`. Built in: the `developer`'s helper is the `writer` |
| `tools.<name>` | a tool mandatory for the roles in `for` (roles, `orchestrator`, or `all` for every agent role); `check` is a shell command that exits 0 when the tool is ready; `skill` is the skill that teaches it. `lgtm config` lists each role's tools under the role and adds their skills to the role's |
| `orchestrator.skills` | skills the orchestrator loads: how the owner wants the run led — branches, limits, what goes into the tracker |
| `hooks` | the harnesses that send `lgtm hook` events, by the drivers of `lgtm hook --help`; `lgtm check` checks their events |
| `review-rounds` | how many review rounds a task gets before the owner decides; 2 unless set |
| `prices` | the LiteLLM price list the report prices requests by: an `https` URL, downloaded at most once a day into the user's cache directory, or a file. LiteLLM's own list unless set |
| `description` | on any role or tool: what it is for, in its author's words |
