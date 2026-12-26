INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round, workflow, start_state, sdk_version) VALUES (1, 'V1-1', 'review', 1, 'feature', 'write', 1);
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha) VALUES
  (1, 'V1-1', 0, 'write', 1, '2026-12-01T00:01:00.000Z', '2026-12-01T00:02:00.000Z', 'DONE', ''),
  (1, 'V1-1', 1, 'review', 1, '2026-12-01T00:02:00.000Z', '', '', '');
INSERT INTO visit_briefs (run, task, visit_seq, seq, kind, slot, role, command, keep, continue_role, continue_in_group, continues_path) VALUES
  (1, 'V1-1', 0, 0, 'assignment', 'dev', 'developer', 'codex exec {brief}', 1, 'developer', 1, '/old/brief.md');
INSERT INTO visit_brief_items (run, task, visit_seq, brief_seq, seq, kind, value) VALUES
  (1, 'V1-1', 0, 0, 0, 'say', 'build it');
INSERT INTO launch_reports (run, task, visit_seq, slot, seq, attempt, role, model, brief_path, outcome) VALUES
  (1, 'V1-1', 0, 'dev', 1, 1, 'developer', 'm', '/b/1-dev.md', 'DONE');
INSERT INTO task_data (run, task, key, value) VALUES (1, 'V1-1', 'branch', 'feat');
INSERT INTO task_checks (run, task, seq, name, program) VALUES (1, 'V1-1', 0, 'git', 'git');
INSERT INTO task_check_args (run, task, check_seq, arg_seq, arg) VALUES (1, 'V1-1', 0, 0, '--version');
