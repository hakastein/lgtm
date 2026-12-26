INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round, workflow, workflow_file, workflow_digest, start_state, reason, sdk_version, has_worktree, entry_key)
  VALUES (1, 'PRE-1', 'write', 1, 'feature', '.lgtm/workflows/feature.js', 'abc12345', 'write', 'existing task', 2, 0, '');
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha, worktree)
  VALUES (1, 'PRE-1', 0, 'write', 1, '2026-12-01T00:01:00.000Z', '', '', '', '');
INSERT INTO visit_briefs (run, task, visit_seq, seq, kind, slot, role)
  VALUES (1, 'PRE-1', 0, 0, 'slot', 'dev', 'developer');
INSERT INTO task_workflow_modules (run, task, path, content)
  VALUES (1, 'PRE-1', 'feature.js', 'exports.description = "pre";');
INSERT INTO task_states (run, task, name, parent, kind, initial_state, seq) VALUES
  (1, 'PRE-1', 'write', '', 'agent', '', 0),
  (1, 'PRE-1', 'done', '', 'exit', '', 1);
INSERT INTO task_assignments (run, task, state, seq, slot, role)
  VALUES (1, 'PRE-1', 'write', 0, 'dev', 'developer');
INSERT INTO task_outcomes (run, task, state, seq, assignment_seq, name, meaning)
  VALUES (1, 'PRE-1', 'write', 0, 0, 'DONE', 'ready');
INSERT INTO task_transitions (run, task, from_state, idx, to_state, outcome)
  VALUES (1, 'PRE-1', 'write', 0, 'done', 'DONE');
