-- +goose Up
-- Signierter Tenant-Kontext, unverändert übernommen aus PoC A (ADR-0022, Proposed).
CREATE SCHEMA ctx AUTHORIZATION daemonica_ctx;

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
GRANT USAGE ON SCHEMA ctx TO daemonica_app, daemonica_owner, daemonica_worker;
GRANT EXECUTE ON FUNCTION ctx.allowed_tenants() TO daemonica_app, daemonica_owner, daemonica_worker;

RESET ROLE;

-- +goose Down
DROP SCHEMA ctx CASCADE;
