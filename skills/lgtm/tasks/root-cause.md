# Root cause

Read every finding before anyone fixes it: is it real, and what made it possible. Read all rounds of the task, then the code the findings name.

**Drop** a finding when the code does not show it; when a test already catches the breakage it asks a test for; when the target branch behaves the same and the task leaves it so; when its input lies outside what the task, the architecture and the documentation promise; or when the owner or an earlier round dropped it. What worked on the target branch and no longer works is always real. A real finding is fixed whatever its severity; correct the severity when the code shows another.

**Name the source** of the rest at `file:line`, one for all the findings it explains. When the next input, caller or state would bring the next finding after a correct fix there, the structure is the source, also where the architecture prescribes it.

| Source | When |
|---|---|
| `CODE` | a mistake in a sound structure |
| `TESTS` | a test is wrong, repeats another or stands at the wrong level, or a named behaviour has none |
| `STRUCTURE` | the responsibility is split wrongly, and another split within what the owner set removes it |
| `OWNER` | only a departure from what the owner set or from the task removes it, or the texts leave open whether the finding is real |

The outcome follows the first source present: `OWNER`, `STRUCTURE`, `TESTS`, `CODE`.

```markdown
1. CODE | TESTS | STRUCTURE | OWNER — <the source, at `file:line`>
   Findings: <round, number and severity of each>
   Breaks: <the line of the task, the architecture or the rule>
   Removes it: <the fix that ends the class; for OWNER, each option with its price now and its upkeep, and your recommendation>
Dropped: <findings> — <the reason they share>
```
