-- +goose Up
-- The stored `pipeline` of a run or task moves to `workflows.task` and overrides the built-in `task` as it overrode the built-in workflow.
UPDATE settings_values
   SET doc = json_remove(json_set(doc, '$.workflows', json_object('task', json(doc -> '$.pipeline'))), '$.pipeline')
 WHERE json_type(doc, '$.pipeline') IS NOT NULL;
