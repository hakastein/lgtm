-- The commit a step on the task's branch ended at belongs to the visit; a task no longer pins one. Old pins are not
-- carried over: the first PASS after the upgrade is recorded without a comparison.
-- +goose Up
ALTER TABLE visits ADD COLUMN commit_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks DROP COLUMN verified_branch;
ALTER TABLE tasks DROP COLUMN verified_commit;
