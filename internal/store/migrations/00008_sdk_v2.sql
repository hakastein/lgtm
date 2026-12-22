-- +goose Up
DROP TABLE task_check_args;
DROP TABLE task_checks;
DROP TABLE task_data;

ALTER TABLE visit_briefs DROP COLUMN command;
ALTER TABLE visit_briefs DROP COLUMN keep;
ALTER TABLE visit_briefs DROP COLUMN continues_path;
ALTER TABLE visit_briefs RENAME COLUMN continue_role TO resume_role;
ALTER TABLE visit_briefs RENAME COLUMN continue_in_group TO resume_in_workflow;
UPDATE visit_briefs SET kind = 'slot' WHERE kind = 'assignment';
