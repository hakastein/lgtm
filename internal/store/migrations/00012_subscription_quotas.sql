-- The readings are a cache: the next refresh fills it.
-- +goose Up
DROP TABLE subscriptions;
CREATE TABLE subscriptions (
  driver  TEXT NOT NULL,
  quota   TEXT NOT NULL,
  checked TEXT NOT NULL,
  limits  TEXT NOT NULL,
  error   TEXT NOT NULL,
  PRIMARY KEY (driver, quota)
);
