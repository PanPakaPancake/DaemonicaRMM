-- +goose Up
-- Identity & Access, Teil 2a (Phase 1 / M5): TOTP und Wiederherstellungscodes.
-- Entscheidungen D-01 (MFA-Pflicht für MSP-Konten), D-14 (10
-- Wiederherstellungscodes), ADR-0024.
--
-- * Das TOTP-Geheimnis steht nur verschlüsselt in der Datenbank
--   (AES-256-GCM, Schlüssel aus einer Datei außerhalb der Datenbank, an den
--   Benutzer gebunden; Paket internal/sealed).
-- * Wiederherstellungscodes stehen nur als SHA-256 in der Datenbank (125 Bit
--   Zufall je Code, daher kein langsamer Hash nötig).
-- * Wie iam.users global (ohne tenant_id, R-032). Ein entfernter Faktor wird
--   gelöscht statt markiert: Ein nicht mehr gültiges Geheimnis soll nicht
--   weiter gespeichert sein. Jede Änderung steht im Audit-Log.

SET ROLE daemonica_owner;

CREATE TABLE iam.mfa_totp (
    user_id       uuid PRIMARY KEY REFERENCES iam.users (id),
    -- Verschlüsseltes Geheimnis ("s1.<Schlüssel-ID>.<Daten>").
    secret_sealed text NOT NULL CHECK (char_length(secret_sealed) <= 512 AND secret_sealed LIKE 's1.%'),
    -- NULL: Einrichtung begonnen, aber noch nicht mit einem Code bestätigt.
    confirmed_at  timestamptz,
    -- Zuletzt angenommener Zeitschritt; ältere und gleiche Codes gelten
    -- nicht mehr (Schutz vor Wiederverwendung).
    last_step     bigint NOT NULL DEFAULT 0 CHECK (last_step >= 0),
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE iam.recovery_codes (
    user_id     uuid NOT NULL REFERENCES iam.users (id),
    code_digest bytea NOT NULL CHECK (octet_length(code_digest) = 32),
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    used_at     timestamptz,
    PRIMARY KEY (user_id, code_digest)
);

REVOKE ALL ON iam.mfa_totp, iam.recovery_codes FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON iam.mfa_totp TO daemonica_app;
GRANT UPDATE (secret_sealed, confirmed_at, last_step, created_at) ON iam.mfa_totp TO daemonica_app;
GRANT SELECT, INSERT, DELETE ON iam.recovery_codes TO daemonica_app;
GRANT UPDATE (used_at) ON iam.recovery_codes TO daemonica_app;
-- Nach abgeschlossener MFA bekommt die Sitzung ein neues Token (ASVS 7.2.4).
GRANT UPDATE (token_digest) ON iam.sessions TO daemonica_app;

RESET ROLE;

-- +goose Down
SET ROLE daemonica_owner;
REVOKE UPDATE (token_digest) ON iam.sessions FROM daemonica_app;
DROP TABLE iam.recovery_codes, iam.mfa_totp;
RESET ROLE;
