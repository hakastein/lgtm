-- +goose Up
UPDATE visits SET outcome = CASE
  WHEN outcome = 'pass' AND step IN ('design', 'design-review', 'development') THEN 'DONE'
  WHEN outcome = 'change' AND step = 'development' THEN 'DESIGN_DOES_NOT_FIT'
  WHEN outcome = 'pass' AND step = 'approval' THEN 'APPROVED'
  WHEN outcome = 'change' THEN 'CHANGES_REQUESTED'
  WHEN outcome = 'pass' AND step = 'landing' THEN 'LANDED'
  WHEN outcome = 'pass' THEN 'PASS'
  WHEN outcome = 'fix' AND step = 'qa' THEN 'FAIL'
  WHEN outcome = 'fix' THEN 'NEEDS_FIX'
  ELSE outcome
END;

UPDATE visits SET step = (
  SELECT p.step FROM visits p WHERE p.run = visits.run AND p.task = visits.task AND p.seq < visits.seq
  ORDER BY p.seq DESC LIMIT 1
) || '-gate'
WHERE step = 'gate';

UPDATE tasks SET step = from_step || '-gate' WHERE step = 'gate';

UPDATE visits SET round = numbered.n
FROM (SELECT run, task, seq, ROW_NUMBER() OVER (PARTITION BY run, task, step ORDER BY seq) AS n FROM visits) AS numbered
WHERE visits.run = numbered.run AND visits.task = numbered.task AND visits.seq = numbered.seq;

UPDATE tasks SET round = COALESCE((
  SELECT v.round FROM visits v WHERE v.run = tasks.run AND v.task = tasks.id AND v.step = tasks.step
  ORDER BY v.seq DESC LIMIT 1
), 0);

ALTER TABLE tasks DROP COLUMN from_step;
