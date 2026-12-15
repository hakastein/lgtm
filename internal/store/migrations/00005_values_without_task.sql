-- LGTM 0.7.0 stored a task's values before it refused the task, which left values of tasks that do not exist.
-- The empty task is the run's own values: they have no task row and stay.
-- +goose Up
DELETE FROM settings_values
WHERE task != ''
  AND NOT EXISTS (SELECT 1 FROM tasks WHERE tasks.run = settings_values.run AND tasks.id = settings_values.task);
