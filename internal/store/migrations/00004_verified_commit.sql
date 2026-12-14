-- +goose Up
ALTER TABLE tasks ADD COLUMN verified_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN verified_commit TEXT NOT NULL DEFAULT '';
