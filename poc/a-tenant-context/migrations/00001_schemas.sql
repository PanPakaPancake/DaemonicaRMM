-- +goose Up
-- Zwei Schemas mit identischen Tabellen, damit beide Varianten direkt verglichen werden können:
--   v1 = naive Sessionvariable (Basislinie, absichtlich angreifbar)
--   v2 = signierter, an die DB-Verbindung gebundener Kontext
CREATE SCHEMA v1 AUTHORIZATION daemonica_owner;
CREATE SCHEMA v2 AUTHORIZATION daemonica_owner;
CREATE SCHEMA ctx AUTHORIZATION daemonica_ctx;

-- +goose Down
DROP SCHEMA ctx CASCADE;
DROP SCHEMA v2 CASCADE;
DROP SCHEMA v1 CASCADE;
