-- DaemonicaRMM – Rollen- und Datenbank-Bootstrap (ADR-0022, M2).
--
-- Wird als PostgreSQL-Superuser in der Zieldatenbank ausgeführt, nur vom
-- Installer bzw. `daemonica-server db bootstrap`, NIE von der laufenden
-- Anwendung. Idempotent: mehrfaches Ausführen ist erlaubt und setzt die
-- Rollenattribute jedes Mal wieder auf die sicheren Werte.
-- Passwörter werden getrennt gesetzt und nie in Git gespeichert.

DO $$
DECLARE
    r record;
BEGIN
    -- name, login, inherit
    FOR r IN SELECT * FROM (VALUES
        -- Besitzer der Fachtabellen. Unterliegt durch FORCE RLS selbst der Mandantentrennung.
        ('daemonica_owner',    false, true),
        -- Besitzer des Tenant-Kontexts (HMAC-Schlüssel, Prüffunktion).
        ('daemonica_ctx',      false, true),
        -- Besitzer eng begrenzter Systemfunktionen ohne Mandantenbezug (SECURITY DEFINER).
        ('daemonica_system',   false, true),
        -- Führt Migrationen aus; darf die drei Besitzerrollen annehmen.
        ('daemonica_migrator', true,  true),
        -- Laufzeitrolle der Anwendung: nur DML, keine Mitgliedschaften.
        ('daemonica_app',      true,  false),
        -- Laufzeitrolle der Hintergrundverarbeitung (Jobs, Outbox, Wartung; M4):
        -- wie daemonica_app ohne Mitgliedschaften, aber mit eigenen Rechten.
        ('daemonica_worker',   true,  false)
    ) AS t(name, login, inherit)
    LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r.name) THEN
            EXECUTE format('CREATE ROLE %I', r.name);
        END IF;
        EXECUTE format('ALTER ROLE %I %s NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION %s',
            r.name,
            CASE WHEN r.login THEN 'LOGIN' ELSE 'NOLOGIN' END,
            CASE WHEN r.inherit THEN 'INHERIT' ELSE 'NOINHERIT' END);
    END LOOP;
END $$;

-- Mitgliedschaften: nur der Migrator darf die Besitzerrollen annehmen.
GRANT daemonica_owner, daemonica_ctx, daemonica_system TO daemonica_migrator;

-- Die Laufzeitrollen dürfen Mitglied keiner Rolle sein (sonst wäre SET ROLE per
-- SQL-Injection möglich). Eventuelle Altlasten entfernen.
DO $$
DECLARE
    m record;
BEGIN
    FOR m IN
        SELECT g.rolname AS grp, u.rolname AS usr FROM pg_auth_members am
        JOIN pg_roles g ON g.oid = am.roleid
        JOIN pg_roles u ON u.oid = am.member
        WHERE u.rolname IN ('daemonica_app', 'daemonica_worker')
    LOOP
        EXECUTE format('REVOKE %I FROM %I', m.grp, m.usr);
    END LOOP;
END $$;

-- Nur die vorgesehenen Rollen dürfen verbinden; nur der Migrator darf Schemas anlegen.
DO $$
BEGIN
    EXECUTE format('REVOKE ALL ON DATABASE %I FROM PUBLIC', current_database());
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO daemonica_app, daemonica_worker, daemonica_migrator', current_database());
    EXECUTE format('GRANT CREATE ON DATABASE %I TO daemonica_migrator', current_database());
END $$;
REVOKE ALL ON SCHEMA public FROM PUBLIC;

-- pgcrypto (HMAC) in eigenem Schema; nur der Tenant-Kontext braucht Zugriff.
CREATE SCHEMA IF NOT EXISTS ext;
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA ext;
REVOKE ALL ON SCHEMA ext FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA ext FROM PUBLIC;
GRANT USAGE ON SCHEMA ext TO daemonica_ctx;
GRANT EXECUTE ON FUNCTION ext.hmac(bytea, bytea, text) TO daemonica_ctx;

-- Schema für die Goose-Versionstabelle.
CREATE SCHEMA IF NOT EXISTS meta AUTHORIZATION daemonica_migrator;
