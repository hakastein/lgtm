INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO calls (run, time, command, task, driver, session) VALUES (1, '2026-12-01T00:00:00.000Z', 'run start', '', 'claude', 'old-orch');
INSERT INTO tasks (run, id, step, round) VALUES (1, 'OLD-1', 'review', 2);
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha) VALUES
  (1, 'OLD-1', 0, 'write', 1, '2026-12-01T00:01:00.000Z', '2026-12-01T00:02:00.000Z', 'DONE', 'abc'),
  (1, 'OLD-1', 1, 'review', 2, '2026-12-01T00:02:00.000Z', '', '', '');
