-- IF NOT EXISTS: a database lgtm made before goose already has these tables.
-- +goose Up
CREATE TABLE IF NOT EXISTS settings_values (
  run   INTEGER NOT NULL REFERENCES runs(id),
  task  TEXT NOT NULL,
  doc   TEXT NOT NULL,
  PRIMARY KEY (run, task)
);
CREATE TABLE IF NOT EXISTS subscriptions (
  driver  TEXT PRIMARY KEY,
  checked TEXT NOT NULL,
  limits  TEXT NOT NULL,
  error   TEXT NOT NULL
);
