-- The context size of a session, in tokens, when its orchestrator was last reminded of its role.
-- +goose Up
ALTER TABLE sessions ADD COLUMN reminded INTEGER NOT NULL DEFAULT 0;
