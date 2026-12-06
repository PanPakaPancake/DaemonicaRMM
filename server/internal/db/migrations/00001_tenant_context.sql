-- +goose Up
-- Signierter, verbindungsgebundener Tenant-Kontext nach ADR-0022.
--
-- Das Backend setzt pro Transaktion daemonica.ctx = 'v1.<key_id>.<payload_hex>.<hmac_hex>'
-- (payload = JSON {"tenants":[...],"pid":<Backend-PID>,"exp":<Unix-Sekunden>}).
-- RLS-Policies rufen ctx.allowed_tenants() auf. Die Funktion prüft Format, Schlüssel,
-- Signatur (zeitkonstant), Verbindung und Ablauf mit einem Schlüssel, den die
-- Laufzeitrolle nicht lesen kann.

CREATE SCHEMA ctx  AUTHORIZATION daemonica_ctx;
CREATE SCHEMA core AUTHORIZATION daemonica_owner;
-- Eng begrenzte Systemfunktionen ohne Mandantenbezug (Auflage ADR-0022, siehe
-- docs/architecture/TENANT_CONTEXT.md).
CREATE SCHEMA sys  AUTHORIZATION daemonica_system;

SET ROLE daemonica_ctx;

-- HMAC-Schlüssel. Mehrere aktive Schlüssel gleichzeitig ermöglichen eine
-- Rotation ohne Unterbrechung (Auflage ADR-0022).
CREATE TABLE ctx.hmac_keys (
    key_id     text PRIMARY KEY CHECK (key_id ~ '^[A-Za-z0-9_-]{1,32}$'),
    secret     bytea NOT NULL CHECK (octet_length(secret) >= 32),
    created_at timestamptz NOT NULL DEFAULT now()
);
REVOKE ALL ON ctx.hmac_keys FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION ctx.deny(reason text) RETURNS void
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    -- Bewusst ohne Details zum erwarteten Wert.
    RAISE EXCEPTION 'daemonica: tenant context rejected (%)', reason
        USING ERRCODE = 'insufficient_privilege';
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION ctx.allowed_tenants() RETURNS uuid[]
    LANGUAGE plpgsql STABLE SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    raw      text := current_setting('daemonica.ctx', true);
    parts    text[];
    k        bytea;
    given    bytea;
    expected bytea;
    diff     int := 0;
    p        jsonb;
BEGIN
    -- Kein Kontext gesetzt: keine Mandanten, also keine Zeilen (fail closed).
    IF raw IS NULL OR raw = '' THEN
        RETURN '{}'::uuid[];
    END IF;

    -- Format streng prüfen, bevor irgendetwas dekodiert wird. Obergrenze für den
    -- Payload: 256 KiB Hex (128 KiB JSON, gut 3.000 Mandanten), damit der HMAC
    -- nicht beliebig große Eingaben verarbeitet.
    parts := string_to_array(raw, '.');
    IF array_length(parts, 1) IS DISTINCT FROM 4
       OR parts[1] <> 'v1'
       OR parts[2] !~ '^[A-Za-z0-9_-]{1,32}$'
       OR length(parts[3]) NOT BETWEEN 2 AND 262144
       OR parts[3] !~ '^([0-9a-f]{2})+$'
       OR parts[4] !~ '^[0-9a-f]{64}$' THEN
        PERFORM ctx.deny('format');
    END IF;

    SELECT secret INTO k FROM ctx.hmac_keys WHERE key_id = parts[2];
    IF k IS NULL THEN
        PERFORM ctx.deny('key');
    END IF;

    -- Zeitkonstanter Vergleich (Auflage ADR-0022): alle 32 Byte werden immer
    -- verglichen; die Laufzeit hängt nicht davon ab, ab welchem Byte die
    -- Signatur abweicht.
    expected := ext.hmac(convert_to(parts[1] || '.' || parts[2] || '.' || parts[3], 'UTF8'), k, 'sha256');
    given := decode(parts[4], 'hex');
    FOR i IN 0..31 LOOP
        diff := diff | (get_byte(expected, i) # get_byte(given, i));
    END LOOP;
    IF diff <> 0 THEN
        PERFORM ctx.deny('signature');
    END IF;

    BEGIN
        p := convert_from(decode(parts[3], 'hex'), 'UTF8')::jsonb;
        -- Bindung an diese DB-Verbindung: ein mitgeschnittener Kontext ist auf
        -- einer anderen Verbindung wertlos.
        IF (p ->> 'pid')::int IS DISTINCT FROM pg_backend_pid() THEN
            PERFORM ctx.deny('connection');
        END IF;
        IF (p ->> 'exp')::bigint IS NULL OR (p ->> 'exp')::bigint < extract(epoch FROM clock_timestamp())::bigint THEN
            PERFORM ctx.deny('expired');
        END IF;
        RETURN ARRAY(SELECT jsonb_array_elements_text(p -> 'tenants')::uuid);
    EXCEPTION
        WHEN insufficient_privilege THEN RAISE;
        WHEN OTHERS THEN PERFORM ctx.deny('payload');
    END;
    RETURN '{}'::uuid[]; -- nicht erreichbar
END $$;
-- +goose StatementEnd

-- Richtet RLS für eine mandantengebundene Tabelle einheitlich ein: ENABLE, FORCE
-- und eine Policy mit USING und WITH CHECK. Läuft mit den Rechten des Aufrufers
-- (Tabellenbesitzer). Auch für jede Partition aufrufen: Partitionen erben RLS nicht.
-- +goose StatementBegin
CREATE FUNCTION ctx.apply_tenant_rls(tbl regclass, col name DEFAULT 'tenant_id') RETURNS void
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', tbl);
    EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY', tbl);
    EXECUTE format('DROP POLICY IF EXISTS tenant_isolation ON %s', tbl);
    -- (SELECT ...)::uuid[]: Prüfung einmal pro Abfrage (InitPlan), nicht pro Zeile.
    EXECUTE format(
        'CREATE POLICY tenant_isolation ON %s AS PERMISSIVE FOR ALL TO PUBLIC '
        'USING (%I = ANY ((SELECT ctx.allowed_tenants())::uuid[])) '
        'WITH CHECK (%I = ANY ((SELECT ctx.allowed_tenants())::uuid[]))',
        tbl, col, col);
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION ctx.deny(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION ctx.allowed_tenants() FROM PUBLIC;
REVOKE ALL ON FUNCTION ctx.apply_tenant_rls(regclass, name) FROM PUBLIC;
GRANT USAGE ON SCHEMA ctx TO daemonica_app, daemonica_owner, daemonica_system;
GRANT EXECUTE ON FUNCTION ctx.allowed_tenants() TO daemonica_app, daemonica_owner, daemonica_system;
GRANT EXECUTE ON FUNCTION ctx.apply_tenant_rls(regclass, name) TO daemonica_owner;

RESET ROLE;

-- +goose Down
DROP SCHEMA sys CASCADE;
DROP SCHEMA core CASCADE;
DROP SCHEMA ctx CASCADE;
