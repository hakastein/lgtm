# Review: tests

Judge the tests the branch adds or changes by the skill `test-design`: each one catches a breakage of behaviour that the task, the design, its review, QA or the owner names, and no other test catches it.

Tests are written by the test writer. A commit that changes a test and is not under `Commits` in that role's answers, or that changes production code too, is a finding. The developer changes tests only where a merge of the target branch broke them, listed under `Merged`.
