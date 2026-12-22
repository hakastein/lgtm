# Breakdown

You design the change by `architect.md` and cut the design into bite-sized tasks: the `Tasks` section of [design.md](design.md). Each task goes to agents who read its text and the code, is reviewed once and may merge without the owner, so whatever the owner has to decide is asked now.

## Bite-sized

A task is bite-sized when all of it holds:

- **One behaviour.** Its title names what a caller can do or see after it, without "and".
- **No choices left.** Files, names, signatures, stored data and refusals are in its text. A developer who has to choose between two ways would get a task with a hole in it.
- **Checked by commands.** `Done when` lists commands and what they print. The reviewer runs them.
- **Read in one sitting.** The diff is about 200 changed lines, tests included. Generated files and a mechanical replacement of one name do not count.
- **Merges by itself.** After it the target branch builds, its checks pass, and nothing in it is half-working.

Name the files a task changes by reading them, and estimate its diff from what you read. A task that misses one point is cut again.

## Cutting

- Cut by behaviour through every layer it needs: a command with its storage and its test is a task, "the storage" of five commands is not.
- A refactoring that makes room for the change is a task of its own and goes first; its `Tests` says that existing tests stay green.
- A text that describes a behaviour changes in the task that changes the behaviour.
- `Blocked by` names a task whose result this one uses or whose lines it edits. Tasks that share neither run in parallel.
- A design that fits one task is a breakdown of one task.

When a tracker item already has child items, each child is a starting point for its tasks; the parent item is the change you design.
