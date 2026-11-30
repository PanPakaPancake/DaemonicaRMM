-- PoC A – Rollen- und Datenbank-Bootstrap.
-- Wird EINMAL als PostgreSQL-Superuser in der Zieldatenbank ausgeführt (später vom Installer),
-- NICHT von der Anwendung. Passwörter werden danach separat gesetzt
-- (ALTER ROLE ... PASSWORD ...) und nie in Git gespeichert.

-- Besitzer der Fachtabellen. Kein Login.
CREATE ROLE daemonica_owner NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
-- Besitzer des Tenant-Kontext-Schemas (HMAC-Schlüssel, SECURITY-DEFINER-Funktionen). Kein Login.
CREATE ROLE daemonica_ctx NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
-- PoC C: Besitzer der Queue-Funktionen (SECURITY DEFINER). Kein Login.
CREATE ROLE daemonica_queue NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
-- Führt Migrationen aus; darf die Besitzerrollen annehmen. Kein Superuser, kein BYPASSRLS.
CREATE ROLE daemonica_migrator LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE
  IN ROLE daemonica_owner, daemonica_ctx, daemonica_queue;
-- Laufzeitrolle der Anwendung: nur DML, keine Mitgliedschaften.
CREATE ROLE daemonica_app LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT;
-- PoC C: Worker-Rolle. Darf Jobs mandantenübergreifend ABHOLEN (eigene, eng begrenzte Policy),
-- verarbeitet sie aber im signierten Kontext des jeweiligen Mandanten.
CREATE ROLE daemonica_worker LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT;

-- Niemand außer den vorgesehenen Rollen darf verbinden oder Objekte anlegen.
DO $$
BEGIN
    EXECUTE format('REVOKE ALL ON DATABASE %I FROM PUBLIC', current_database());
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO daemonica_app, daemonica_worker, daemonica_migrator', current_database());
    EXECUTE format('GRANT CREATE ON DATABASE %I TO daemonica_migrator', current_database());
END $$;
REVOKE ALL ON SCHEMA public FROM PUBLIC;

-- pgcrypto (HMAC) in eigenem Schema; nur daemonica_ctx braucht Zugriff.
CREATE SCHEMA ext;
CREATE EXTENSION pgcrypto WITH SCHEMA ext;
REVOKE ALL ON SCHEMA ext FROM PUBLIC;
GRANT USAGE ON SCHEMA ext TO daemonica_ctx;

-- Eigenes Schema für die Goose-Versionstabelle.
CREATE SCHEMA meta AUTHORIZATION daemonica_migrator;
