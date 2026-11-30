-- +goose Up
-- Variante 2: signierter Tenant-Kontext.
--
-- Das Backend setzt pro Transaktion (SET LOCAL / set_config(..., true)) die Variable
-- daemonica.ctx = 'v1.<key_id>.<payload_hex>.<hmac_hex>'.
-- payload = JSON {"tenants":[...], "pid":<Backend-PID>, "exp":<Unix-Sekunden>}.
-- Die RLS-Policies vertrauen der Variable NICHT direkt, sondern rufen ctx.allowed_tenants()
-- auf. Diese SECURITY-DEFINER-Funktion prüft HMAC, Backend-PID und Ablauf mit einem
-- Schlüssel, den die Laufzeitrolle nicht lesen kann. Eine SQL-Injection kann die Variable
-- zwar setzen, aber keine gültige Signatur für einen fremden Mandanten erzeugen.

SET ROLE daemonica_ctx;

CREATE TABLE ctx.hmac_keys (
    key_id     text PRIMARY KEY CHECK (key_id ~ '^[A-Za-z0-9_-]{1,32}$'),
    secret     bytea NOT NULL CHECK (octet_length(secret) >= 32),
    active     boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);
REVOKE ALL ON ctx.hmac_keys FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION ctx.deny(reason text) RETURNS void
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    -- Bewusst ohne Details zum erwarteten Wert, um nichts über den Schlüssel zu verraten.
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
    expected text;
    p        jsonb;
BEGIN
    -- Kein Kontext gesetzt: keine Mandanten, also keine Zeilen (fail closed).
    IF raw IS NULL OR raw = '' THEN
        RETURN '{}'::uuid[];
    END IF;

    parts := string_to_array(raw, '.');
    IF array_length(parts, 1) IS DISTINCT FROM 4 OR parts[1] <> 'v1' THEN
        PERFORM ctx.deny('format');
    END IF;

    SELECT secret INTO k FROM ctx.hmac_keys WHERE key_id = parts[2] AND active;
    IF k IS NULL THEN
        PERFORM ctx.deny('key');
    END IF;

    expected := encode(ext.hmac(convert_to(parts[1] || '.' || parts[2] || '.' || parts[3], 'UTF8'), k, 'sha256'), 'hex');
    IF expected <> lower(parts[4]) THEN
        PERFORM ctx.deny('signature');
    END IF;

    p := convert_from(decode(parts[3], 'hex'), 'UTF8')::jsonb;

    -- Bindung an diese DB-Verbindung: ein mitgeschnittener Kontext ist auf einer
    -- anderen Verbindung wertlos.
    IF (p ->> 'pid')::int IS DISTINCT FROM pg_backend_pid() THEN
        PERFORM ctx.deny('connection');
    END IF;
    IF (p ->> 'exp')::bigint < extract(epoch FROM clock_timestamp())::bigint THEN
        PERFORM ctx.deny('expired');
    END IF;

    RETURN ARRAY(SELECT jsonb_array_elements_text(p -> 'tenants')::uuid);
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION ctx.deny(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION ctx.allowed_tenants() FROM PUBLIC;
GRANT USAGE ON SCHEMA ctx TO daemonica_app, daemonica_owner;
GRANT EXECUTE ON FUNCTION ctx.allowed_tenants() TO daemonica_app, daemonica_owner;

SET ROLE daemonica_owner;

CREATE TABLE v2.tenants (
    id   uuid PRIMARY KEY,
    name text NOT NULL
);
CREATE TABLE v2.devices (
    tenant_id uuid NOT NULL REFERENCES v2.tenants (id),
    id        uuid NOT NULL DEFAULT gen_random_uuid(),
    hostname  text NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE TABLE v2.jobs (
    tenant_id uuid NOT NULL,
    id        uuid NOT NULL DEFAULT gen_random_uuid(),
    device_id uuid NOT NULL,
    action    text NOT NULL,
    PRIMARY KEY (tenant_id, id),
    FOREIGN KEY (tenant_id, device_id) REFERENCES v2.devices (tenant_id, id)
);

ALTER TABLE v2.tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2.tenants FORCE ROW LEVEL SECURITY;
ALTER TABLE v2.devices ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2.devices FORCE ROW LEVEL SECURITY;
ALTER TABLE v2.jobs    ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2.jobs    FORCE ROW LEVEL SECURITY;

-- (SELECT ...)::uuid[] sorgt dafür, dass die Prüfung einmal pro Abfrage (InitPlan) und nicht
-- einmal pro Zeile läuft.
CREATE POLICY tenant_isolation ON v2.tenants
    USING (id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));
CREATE POLICY tenant_isolation ON v2.devices
    USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));
CREATE POLICY tenant_isolation ON v2.jobs
    USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));

-- Eine View ohne security_invoker läuft mit den Rechten des Besitzers. Durch FORCE RLS
-- gilt die Policy auch für den Besitzer; der Test prüft das.
CREATE VIEW v2.device_jobs AS
    SELECT d.tenant_id, d.hostname, j.action
    FROM v2.devices d JOIN v2.jobs j ON j.tenant_id = d.tenant_id AND j.device_id = d.id;

REVOKE ALL ON ALL TABLES IN SCHEMA v2 FROM PUBLIC;
GRANT USAGE ON SCHEMA v2 TO daemonica_app;
GRANT SELECT ON v2.tenants, v2.device_jobs TO daemonica_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON v2.devices, v2.jobs TO daemonica_app;

RESET ROLE;

-- +goose Down
DROP VIEW v2.device_jobs;
DROP TABLE v2.jobs, v2.devices, v2.tenants;
DROP FUNCTION ctx.allowed_tenants();
DROP FUNCTION ctx.deny(text);
DROP TABLE ctx.hmac_keys;
