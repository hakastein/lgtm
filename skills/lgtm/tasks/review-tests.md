# Review: tests

Judge the tests the branch adds or changes by the skill `test-design`, in both directions:

- a behaviour that the task, the architecture, its review, QA or the owner names, and no test that fails when it breaks;
- a test, or a row of its table, that no mistake in the code would fail, or that another one already covers: it goes.

Only the test writer changes tests. A test changed by the developer is a finding, unless a merge of the target branch broke it.
