# Review: tests

Judge the tests the branch adds or changes by the skill `test-design`, in both directions:

- a behaviour that the task, the design, its review, QA or the owner names, and no test that fails when it breaks;
- a test, or a row of its table, that no mistake in the code would fail, or that another one already covers: it goes.

Tests are written by the test writer. A commit that changes a test and is not under `Commits` in that role's answers, or that changes production code too, is a finding. The developer changes tests only where a merge of the target branch broke them, listed under `Merged`.
