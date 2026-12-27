-- The time of the session's request at which its orchestrator was last reminded of its role; empty before the first.
-- +goose Up
ALTER TABLE sessions ADD COLUMN reminded_at TEXT NOT NULL DEFAULT '';
