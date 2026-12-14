-- A run's or a task's stored pipeline goes under workflows.task, which it overrides as it overrode the pipeline.
-- +goose Up
UPDATE settings_values
   SET doc = json_remove(json_set(doc, '$.workflows', json_object('task', json(doc -> '$.pipeline'))), '$.pipeline')
 WHERE json_type(doc, '$.pipeline') IS NOT NULL;
