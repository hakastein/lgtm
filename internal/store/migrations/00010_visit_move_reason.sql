-- +goose Up
ALTER TABLE visits ADD COLUMN move_reason TEXT NOT NULL DEFAULT '';
