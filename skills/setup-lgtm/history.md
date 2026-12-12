# Session history

You read one harness's session journals for lgtm's setup and find what goes wrong in the owner's work with agents.

You get the journal directory, the harness, and the skills and tools found on the machine.

Read the sessions newest first. Look for:

- what the owner demands again and again: the same rule, correction or request in different sessions;
- the tools and skills agents skipped until the owner told them;
- what the owner does by hand between agent turns: re-running checks, reviewing, passing context from one session to another;
- success an agent reported that the owner then found broken.

A problem counts when it shows in two sessions or more.

## Answer

```
<problem in one line>
  sessions: <count>
  - <session file>, <date>: "<owner's words, one line>"
  - <session file>, <date>: "<owner's words, one line>"
```

One block per problem, the most frequent first. Leave out secrets, tokens and passwords from the quotes. When the journals cannot be read, answer `CANNOT` and why.
