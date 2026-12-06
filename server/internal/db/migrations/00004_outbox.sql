-- +goose Up
-- Transactional Outbox für Domain Events (Phase 1 / M4, ADR-0011, Muster aus PoC C).
--
-- * Ein Modul schreibt sein Event in derselben Transaktion wie die fachliche
--   Änderung (events.outbox). Rollt die Transaktion zurück, gibt es kein Event.
-- * Der Relay (Worker) holt Events über sys.claim_outbox ab: Lease mit
--   Fencing-Token, FOR NO KEY UPDATE SKIP LOCKED. Die Funktion liefert nur
--   IDs und Typ, nie den Inhalt; den liest der Worker im Tenant-Kontext.
-- * Zustellung mindestens einmal. Empfänger deduplizieren über events.inbox
--   in derselben Transaktion wie ihre Wirkung.
-- * Nach max. 25 Fehlversuchen bleibt ein Event als „dead“ liegen.

CREATE SCHEMA events AUTHORIZATION daemonica_owner;

SET ROLE daemonica_owner;

CREATE TABLE events.outbox (
    tenant_id    uuid NOT NULL REFERENCES core.tenants (id),
    id           uuid NOT NULL DEFAULT gen_random_uuid(),
    event_type   text NOT NULL CHECK (char_length(event_type) <= 100
                                      AND event_type ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$'),
    payload      jsonb NOT NULL DEFAULT '{}'::jsonb
                 CHECK (jsonb_typeof(payload) = 'object' AND octet_length(payload::text) <= 65536),
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    attempts     int NOT NULL DEFAULT 0,
    lease_token  uuid,
    lease_until  timestamptz,
    available_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    last_error   text CHECK (char_length(last_error) <= 2000),
    published_at timestamptz,
    dead_at      timestamptz,
    PRIMARY KEY (tenant_id, id)
);
SELECT ctx.apply_tenant_rls('events.outbox');
-- Abholindex über alle Mandanten (nur für sys.claim_outbox).
CREATE INDEX outbox_pending ON events.outbox (available_at) WHERE published_at IS NULL AND dead_at IS NULL;
CREATE INDEX outbox_published ON events.outbox (published_at) WHERE published_at IS NOT NULL;

-- Empfängerseitige Deduplizierung: je Empfänger und Event höchstens eine Wirkung.
CREATE TABLE events.inbox (
    tenant_id    uuid NOT NULL,
    consumer     text NOT NULL CHECK (char_length(consumer) <= 100 AND consumer ~ '^[a-z][a-z0-9_.]*$'),
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, consumer, event_id),
    FOREIGN KEY (tenant_id) REFERENCES core.tenants (id)
);
SELECT ctx.apply_tenant_rls('events.inbox');
CREATE INDEX inbox_processed ON events.inbox (processed_at);

REVOKE ALL ON events.outbox, events.inbox FROM PUBLIC;
GRANT USAGE ON SCHEMA events TO daemonica_app, daemonica_worker, daemonica_system;
-- Anwendung: Events nur schreiben (RETURNING id braucht SELECT auf id).
GRANT INSERT (tenant_id, event_type, payload) ON events.outbox TO daemonica_app, daemonica_worker;
GRANT SELECT (tenant_id, id) ON events.outbox TO daemonica_app;
-- Worker: Inhalt im Tenant-Kontext lesen, Inbox führen.
GRANT SELECT ON events.outbox TO daemonica_worker;
GRANT SELECT, INSERT ON events.inbox TO daemonica_worker;

-- Systemrolle (nur über die Funktionen unten): keine Spalte payload.
GRANT SELECT (tenant_id, id, event_type, created_at, attempts, lease_token, lease_until,
              available_at, published_at, dead_at),
      UPDATE (attempts, lease_token, lease_until, available_at, last_error, published_at, dead_at),
      DELETE
    ON events.outbox TO daemonica_system;
GRANT SELECT (tenant_id, consumer, event_id, processed_at), DELETE ON events.inbox TO daemonica_system;
-- Eng begrenzte Policies nur für daemonica_system (TENANT_CONTEXT.md Abschnitt 5).
CREATE POLICY system_relay ON events.outbox FOR SELECT TO daemonica_system USING (true);
CREATE POLICY system_relay_update ON events.outbox FOR UPDATE TO daemonica_system
    USING (published_at IS NULL AND dead_at IS NULL) WITH CHECK (true);
CREATE POLICY system_purge ON events.outbox FOR DELETE TO daemonica_system
    USING (published_at IS NOT NULL OR dead_at IS NOT NULL);
CREATE POLICY system_purge_select ON events.inbox FOR SELECT TO daemonica_system USING (true);
CREATE POLICY system_purge ON events.inbox FOR DELETE TO daemonica_system USING (true);

RESET ROLE;
SET ROLE daemonica_system;

-- +goose StatementBegin
CREATE FUNCTION sys.claim_outbox(p_limit int, p_lease interval)
    RETURNS TABLE (tenant_id uuid, id uuid, event_type text, attempts int, lease_token uuid)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF p_limit IS NULL OR p_limit NOT BETWEEN 1 AND 1000
       OR p_lease IS NULL OR p_lease NOT BETWEEN interval '1 second' AND interval '1 hour' THEN
        RAISE EXCEPTION 'claim_outbox: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    RETURN QUERY
    WITH c AS (
        SELECT o.tenant_id, o.id FROM events.outbox o
        WHERE o.published_at IS NULL AND o.dead_at IS NULL
          AND o.available_at <= clock_timestamp()
          AND (o.lease_until IS NULL OR o.lease_until < clock_timestamp())
        ORDER BY o.available_at
        LIMIT p_limit
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE events.outbox o
       SET attempts = o.attempts + 1, lease_token = gen_random_uuid(),
           lease_until = clock_timestamp() + p_lease
      FROM c WHERE o.tenant_id = c.tenant_id AND o.id = c.id
    RETURNING o.tenant_id, o.id, o.event_type, o.attempts, o.lease_token;
END $$;
-- +goose StatementEnd

-- Zustellung bestätigen. false = Lease verloren (ein anderer Relay ist dran).
-- +goose StatementBegin
CREATE FUNCTION sys.ack_outbox(p_tenant uuid, p_id uuid, p_token uuid)
    RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    UPDATE events.outbox SET published_at = clock_timestamp(), lease_token = NULL, lease_until = NULL,
                             last_error = NULL
     WHERE tenant_id = p_tenant AND id = p_id AND lease_token = p_token
       AND published_at IS NULL AND dead_at IS NULL;
    RETURN FOUND;
END $$;
-- +goose StatementEnd

-- Fehlschlag: erneuter Versuch mit exponentiellem Backoff (max. 1 h) oder dead.
-- Liefert 'retry', 'dead' oder NULL (Lease verloren).
-- +goose StatementBegin
CREATE FUNCTION sys.nack_outbox(p_tenant uuid, p_id uuid, p_token uuid, p_error text)
    RETURNS text
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    a int;
BEGIN
    UPDATE events.outbox
       SET available_at = clock_timestamp()
                          + least(interval '1 second' * power(2, least(attempts, 12)), interval '1 hour')
                          * (0.5 + random() / 2),
           dead_at = CASE WHEN attempts >= 25 THEN clock_timestamp() END,
           lease_token = NULL, lease_until = NULL, last_error = left(p_error, 2000)
     WHERE tenant_id = p_tenant AND id = p_id AND lease_token = p_token
       AND published_at IS NULL AND dead_at IS NULL
    RETURNING attempts INTO a;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    RETURN CASE WHEN a >= 25 THEN 'dead' ELSE 'retry' END;
END $$;
-- +goose StatementEnd

-- Aufräumen: veröffentlichte Events und Inbox-Einträge nach Ablauf der
-- Aufbewahrung löschen. Untergrenze 1 Tag, damit verspätete Duplikate noch
-- erkannt werden. Liefert die Zahl gelöschter Zeilen.
-- +goose StatementBegin
CREATE FUNCTION sys.purge_outbox(p_published_older_than interval, p_dead_older_than interval)
    RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    n bigint; m bigint;
BEGIN
    IF p_published_older_than IS NULL OR p_published_older_than < interval '1 day'
       OR p_dead_older_than IS NULL OR p_dead_older_than < interval '7 days' THEN
        RAISE EXCEPTION 'purge_outbox: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    DELETE FROM events.outbox
     WHERE (published_at < clock_timestamp() - p_published_older_than)
        OR (dead_at < clock_timestamp() - p_dead_older_than);
    GET DIAGNOSTICS n = ROW_COUNT;
    -- Inbox länger halten als die Outbox, damit Duplikate sicher erkannt werden.
    DELETE FROM events.inbox WHERE processed_at < clock_timestamp() - 2 * p_published_older_than;
    GET DIAGNOSTICS m = ROW_COUNT;
    RETURN n + m;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION sys.claim_outbox(int, interval), sys.ack_outbox(uuid, uuid, uuid),
    sys.nack_outbox(uuid, uuid, uuid, text), sys.purge_outbox(interval, interval) FROM PUBLIC;
GRANT USAGE ON SCHEMA sys TO daemonica_worker;
GRANT EXECUTE ON FUNCTION sys.claim_outbox(int, interval), sys.ack_outbox(uuid, uuid, uuid),
    sys.nack_outbox(uuid, uuid, uuid, text), sys.purge_outbox(interval, interval) TO daemonica_worker;

RESET ROLE;

-- +goose Down
DROP FUNCTION sys.purge_outbox(interval, interval);
DROP FUNCTION sys.nack_outbox(uuid, uuid, uuid, text);
DROP FUNCTION sys.ack_outbox(uuid, uuid, uuid);
DROP FUNCTION sys.claim_outbox(int, interval);
DROP SCHEMA events CASCADE;
