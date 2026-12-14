-- +goose Up
-- A stored pipeline overrides the built-in task as it overrode the built-in workflow. v0.5.0 read the key `pipeline` in any case, so `Pipeline` moves too.
UPDATE settings_values
   SET doc = json_set(
         json_patch(doc, (SELECT json_group_object(key, NULL) FROM json_each(settings_values.doc) WHERE lower(key) = 'pipeline')),
         '$.workflows',
         json_object('task', json((SELECT settings_values.doc -> key FROM json_each(settings_values.doc)
                                    WHERE lower(key) = 'pipeline' ORDER BY key = 'pipeline' DESC LIMIT 1))))
 WHERE EXISTS (SELECT 1 FROM json_each(doc) WHERE lower(key) = 'pipeline');
