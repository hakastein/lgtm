-- +goose Up
-- A stored pipeline overrides the built-in task as it overrode the built-in pipeline. One that is null or {} is removed,
-- not moved: {} changed nothing, and null left the run with no pipeline.
UPDATE settings_values
   SET doc = json_remove(json_set(doc, '$.workflows', json_object('task', json(doc -> '$.pipeline'))), '$.pipeline')
 WHERE json_type(doc, '$.pipeline') = 'object' AND doc -> '$.pipeline' != '{}';
UPDATE settings_values SET doc = json_remove(doc, '$.pipeline') WHERE json_type(doc, '$.pipeline') IS NOT NULL;
