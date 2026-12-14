-- +goose Up
-- A stored pipeline overrides the built-in task as it overrode the built-in pipeline. One that is not an object, or is
-- {}, is removed, not moved: it holds no machine to move.
UPDATE settings_values
   SET doc = json_remove(json_set(doc, '$.workflows', json_object('task', json(doc -> '$.pipeline'))), '$.pipeline')
 WHERE json_type(doc, '$.pipeline') = 'object' AND doc -> '$.pipeline' != '{}';
UPDATE settings_values SET doc = json_remove(doc, '$.pipeline') WHERE json_type(doc, '$.pipeline') IS NOT NULL;
