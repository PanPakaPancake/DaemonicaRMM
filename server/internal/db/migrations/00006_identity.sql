-- +goose Up
-- Identity & Access, Teil 1 (Phase 1 / M5): Benutzer, Passwörter, Sitzungen,
-- Einmal-Codes. Entscheidungen D-01, D-02, D-06, D-09 bis D-14
-- (docs/adr/PHASE1_DECISIONS.md), Entwurf ADR-0024.
--
-- * Eine Installation gehört genau einem MSP (D-09). Der MSP ist selbst ein
--   Mandant (core.tenants.kind = 'msp'); Audit-Einträge ohne Kundenbezug
--   (Anmeldung, Einrichtung, Benutzerverwaltung) landen in seiner Kette.
-- * Benutzer, Sitzungen und Einmal-Codes sind global (ohne tenant_id): Die
--   Anmeldung passiert, bevor ein Tenant-Kontext existiert. Geschützt werden
--   sie durch die Anwendungsautorisierung, Spaltenrechte und dadurch, dass
--   nur Hashes gespeichert werden (Passwort: Argon2id; Tokens: SHA-256 von
--   256 Zufallsbits). Mandantenrechte (Mitgliedschaften) sind
--   mandantengebunden und kommen mit Teil 3.
-- * Kein DELETE für die Anwendung: Benutzer werden deaktiviert, Sitzungen
--   widerrufen. Aufräumen nur über sys.purge_identity (Worker).

CREATE SCHEMA iam AUTHORIZATION daemonica_owner;

SET ROLE daemonica_owner;

ALTER TABLE core.tenants
    ADD COLUMN kind text NOT NULL DEFAULT 'customer' CHECK (kind IN ('msp', 'customer'));
-- Höchstens ein MSP-Mandant je Installation (D-09).
CREATE UNIQUE INDEX tenants_single_msp ON core.tenants ((true)) WHERE kind = 'msp';

CREATE TABLE iam.users (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Anmeldename, von der Anwendung kleingeschrieben übergeben.
    login               text NOT NULL UNIQUE
                        CHECK (char_length(login) BETWEEN 3 AND 100
                               AND login = lower(login)
                               AND login ~ '^[a-z0-9][a-z0-9._@+-]*$'),
    display_name        text NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 200),
    kind                text NOT NULL CHECK (kind IN ('msp', 'customer')),
    -- Feste Rollen (D-10). MSP-Konten haben genau eine MSP-Rolle; Kundenrollen
    -- hängen an der Mitgliedschaft im Kundenmandanten (Teil 3).
    msp_role            text CHECK (msp_role IN ('platform_admin', 'msp_admin', 'technician', 'technician_readonly')),
    status              text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    password_hash       text CHECK (char_length(password_hash) <= 256),
    password_changed_at timestamptz,
    -- MFA ist für MSP-Konten Pflicht (D-01), für Kundenkonten einschaltbar.
    mfa_required        boolean NOT NULL DEFAULT true,
    -- Fehlversuche (D-12): Zähler im 15-Minuten-Fenster ab failed_since.
    failed_count        int NOT NULL DEFAULT 0 CHECK (failed_count >= 0),
    failed_since        timestamptz,
    locked_until        timestamptz,
    last_login_at       timestamptz,
    created_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((kind = 'msp') = (msp_role IS NOT NULL)),
    CHECK (kind <> 'msp' OR mfa_required)
);

CREATE TABLE iam.sessions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES iam.users (id),
    -- SHA-256 des Sitzungstokens; das Token selbst steht nur im Cookie.
    token_digest    bytea NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    last_seen_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- D-02: 30 min Leerlauf, 12 h maximal (beides von der Anwendung gesetzt).
    idle_expires_at timestamptz NOT NULL,
    expires_at      timestamptz NOT NULL,
    -- Zeitpunkt der letzten erfolgreichen MFA in dieser Sitzung (Teil 2).
    mfa_at          timestamptz,
    revoked_at      timestamptz,
    revoke_reason   text CHECK (revoke_reason IN ('logout', 'logout_all', 'password_changed', 'admin', 'user_disabled', 'mfa_reset')),
    client          text CHECK (char_length(client) <= 200),
    CHECK (idle_expires_at <= expires_at)
);
CREATE INDEX sessions_by_user ON iam.sessions (user_id, created_at);
CREATE INDEX sessions_expired ON iam.sessions (expires_at);

-- Einmal-Codes und -Links: Einrichtungscode (D-06), Passwort-Reset (D-14).
CREATE TABLE iam.one_time_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purpose      text NOT NULL CHECK (purpose IN ('setup', 'password_reset')),
    user_id      uuid REFERENCES iam.users (id),
    token_digest bytea NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    CHECK ((purpose = 'setup') = (user_id IS NULL)),
    CHECK (expires_at > created_at)
);
CREATE INDEX one_time_tokens_expired ON iam.one_time_tokens (expires_at);

REVOKE ALL ON iam.users, iam.sessions, iam.one_time_tokens FROM PUBLIC;
GRANT USAGE ON SCHEMA iam TO daemonica_app, daemonica_system;
GRANT SELECT, INSERT ON iam.users TO daemonica_app;
GRANT UPDATE (display_name, msp_role, status, password_hash, password_changed_at, mfa_required,
              failed_count, failed_since, locked_until, last_login_at, updated_at)
    ON iam.users TO daemonica_app;
GRANT SELECT, INSERT ON iam.sessions TO daemonica_app;
GRANT UPDATE (last_seen_at, idle_expires_at, mfa_at, revoked_at, revoke_reason) ON iam.sessions TO daemonica_app;
GRANT SELECT, INSERT ON iam.one_time_tokens TO daemonica_app;
GRANT UPDATE (used_at) ON iam.one_time_tokens TO daemonica_app;

-- Systemrolle: nur Aufräumen abgelaufener Einträge.
GRANT SELECT (id, expires_at, revoked_at), DELETE ON iam.sessions TO daemonica_system;
GRANT SELECT (id, expires_at, used_at), DELETE ON iam.one_time_tokens TO daemonica_system;
GRANT USAGE ON SCHEMA core TO daemonica_system;
GRANT SELECT (id, kind) ON core.tenants TO daemonica_system;
CREATE POLICY system_msp_lookup ON core.tenants FOR SELECT TO daemonica_system USING (kind = 'msp');
INSERT INTO jobs.schedules (name, every) VALUES ('iam.purge', interval '1 hour');

RESET ROLE;
SET ROLE daemonica_system;

-- ID des MSP-Mandanten (oder NULL vor der Einrichtung). Liefert nur die ID,
-- die die Anwendung für den Tenant-Kontext globaler Audit-Einträge braucht.
-- +goose StatementBegin
CREATE FUNCTION sys.msp_tenant_id()
    RETURNS uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$ SELECT t.id FROM core.tenants t WHERE t.kind = 'msp' $$;
-- +goose StatementEnd

-- Löscht Sitzungen und Einmal-Codes, die seit mindestens p_keep abgelaufen
-- sind (Sitzungsliste zeigt abgelaufene Sitzungen noch eine Weile).
-- +goose StatementBegin
CREATE FUNCTION sys.purge_identity(p_keep interval)
    RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    n bigint;
    m bigint;
BEGIN
    IF p_keep IS NULL OR p_keep < interval '1 day' THEN
        RAISE EXCEPTION 'purge_identity: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    DELETE FROM iam.sessions s
     WHERE s.expires_at < clock_timestamp() - p_keep
        OR s.revoked_at < clock_timestamp() - p_keep;
    GET DIAGNOSTICS n = ROW_COUNT;
    DELETE FROM iam.one_time_tokens o WHERE o.expires_at < clock_timestamp() - p_keep;
    GET DIAGNOSTICS m = ROW_COUNT;
    RETURN n + m;
END $$;
-- +goose StatementEnd

RESET ROLE;

REVOKE ALL ON FUNCTION sys.msp_tenant_id(), sys.purge_identity(interval) FROM PUBLIC;
-- Die Anwendung darf im Schema sys nur die ausdrücklich freigegebenen
-- Funktionen aufrufen (alle anderen haben kein EXECUTE für sie).
GRANT USAGE ON SCHEMA sys TO daemonica_app;
GRANT EXECUTE ON FUNCTION sys.msp_tenant_id() TO daemonica_app, daemonica_worker;
GRANT EXECUTE ON FUNCTION sys.purge_identity(interval) TO daemonica_worker;

-- +goose Down
REVOKE USAGE ON SCHEMA sys FROM daemonica_app;
DROP FUNCTION sys.purge_identity(interval);
DROP FUNCTION sys.msp_tenant_id();
SET ROLE daemonica_owner;
DELETE FROM jobs.schedules WHERE name = 'iam.purge';
DROP POLICY system_msp_lookup ON core.tenants;
REVOKE SELECT (id, kind) ON core.tenants FROM daemonica_system;
DROP TABLE iam.one_time_tokens, iam.sessions, iam.users;
DROP INDEX core.tenants_single_msp;
ALTER TABLE core.tenants DROP COLUMN kind;
RESET ROLE;
DROP SCHEMA iam;
