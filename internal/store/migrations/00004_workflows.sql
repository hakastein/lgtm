-- +goose Up
-- A stored pipeline overrides the built-in task as it overrode the built-in pipeline. v0.5.0 read `pipeline` in any
-- case and, of two spellings, took the last in byte order: the lowercase one when present.
-- json_patch with a null for each spelling removes them all. A pipeline that is null or {} is removed, not moved: {}
-- changed nothing, and null left the run with no pipeline.
UPDATE settings_values
   SET doc = (SELECT CASE WHEN p.value IN ('null', '{}') THEN s.doc
                          ELSE json_set(s.doc, '$.workflows', json_object('task', json(p.value))) END
                FROM (SELECT settings_values.doc -> key AS value FROM json_each(settings_values.doc)
                       WHERE lower(key) = 'pipeline' ORDER BY key DESC LIMIT 1) AS p,
                     (SELECT json_patch(settings_values.doc, json_group_object(key, NULL)) AS doc FROM json_each(settings_values.doc)
                       WHERE lower(key) = 'pipeline') AS s)
 WHERE EXISTS (SELECT 1 FROM json_each(doc) WHERE lower(key) = 'pipeline');
