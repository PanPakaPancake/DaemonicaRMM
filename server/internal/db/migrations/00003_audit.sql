-- +goose Up
-- Audit-Log (Phase 1 / M4): nur anhängen, nie ändern; je Mandant eine
-- Hash-Kette, die nachträgliche Änderungen erkennbar macht.
--
-- Schutz:
-- * Die Anwendung darf nur einfügen und lesen (Spaltenrechte), nie ändern oder
--   löschen. Reihenfolge, Zeitstempel und Hashes setzt ausschließlich der
--   Trigger audit.chain_append; Werte des Aufrufers werden überschrieben.
-- * UPDATE, DELETE und TRUNCATE werden zusätzlich per Trigger abgewiesen, auch
--   für den Tabellenbesitzer.
-- * Wer die Trigger umgeht (Superuser), wird durch audit.verify_chain erkannt.
--   Grenze: Das Abschneiden der neuesten Einträge zusammen mit dem Kettenkopf
--   erkennt erst ein externer Abgleich des Kettenkopfs (später, siehe
--   docs/architecture/AUDIT_JOBS_OUTBOX.md).
-- * Mandantentrennung per RLS wie überall (ADR-0022).

CREATE SCHEMA audit AUTHORIZATION daemonica_owner;

SET ROLE daemonica_owner;

-- Kettenkopf je Mandant: letzte Sequenznummer und letzter Hash. Die Zeilensperre
-- darauf serialisiert die Audit-Einträge eines Mandanten.
CREATE TABLE audit.chain_heads (
    tenant_id uuid PRIMARY KEY REFERENCES core.tenants (id),
    last_seq  bigint NOT NULL CHECK (last_seq >= 0),
    last_hash bytea NOT NULL CHECK (octet_length(last_hash) = 32)
);
SELECT ctx.apply_tenant_rls('audit.chain_heads');

CREATE TABLE audit.events (
    tenant_id   uuid NOT NULL REFERENCES core.tenants (id),
    seq         bigint NOT NULL CHECK (seq >= 1),
    id          uuid NOT NULL,
    occurred_at timestamptz NOT NULL,
    actor_type  text NOT NULL CHECK (actor_type IN ('user', 'service_account', 'agent', 'system')),
    actor_id    text CHECK (char_length(actor_id) BETWEEN 1 AND 200),
    action      text NOT NULL CHECK (char_length(action) <= 100
                                     AND action ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$'),
    target_type text CHECK (char_length(target_type) <= 100 AND target_type ~ '^[a-z][a-z0-9_.]*$'),
    target_id   text CHECK (char_length(target_id) BETWEEN 1 AND 200),
    outcome     text NOT NULL CHECK (outcome IN ('success', 'failure', 'denied')),
    request_id  text CHECK (request_id ~ '^[0-9a-f]{32}$'),
    details     jsonb NOT NULL DEFAULT '{}'::jsonb
                CHECK (jsonb_typeof(details) = 'object' AND octet_length(details::text) <= 16384),
    prev_hash   bytea NOT NULL CHECK (octet_length(prev_hash) = 32),
    hash        bytea NOT NULL CHECK (octet_length(hash) = 32),
    PRIMARY KEY (tenant_id, seq),
    UNIQUE (tenant_id, id)
);
SELECT ctx.apply_tenant_rls('audit.events');
CREATE INDEX events_by_time ON audit.events (tenant_id, occurred_at);
CREATE INDEX events_by_target ON audit.events (tenant_id, target_type, target_id);

-- Kanonische Darstellung eines Eintrags für den Hash. jsonb sortiert die
-- Schlüssel deterministisch; der Zeitstempel geht als Mikrosekunden seit 1970
-- ein, damit die Zeitzone der Sitzung keine Rolle spielt.
-- +goose StatementBegin
CREATE FUNCTION audit.canonical(e audit.events) RETURNS bytea
    LANGUAGE sql IMMUTABLE
    SET search_path = pg_catalog, pg_temp
    AS $$
    SELECT convert_to(jsonb_build_object(
        'v', 1,
        'tenant_id', e.tenant_id,
        'seq', e.seq,
        'id', e.id,
        'occurred_at_us', (extract(epoch FROM e.occurred_at) * 1000000)::bigint,
        'actor_type', e.actor_type,
        'actor_id', e.actor_id,
        'action', e.action,
        'target_type', e.target_type,
        'target_id', e.target_id,
        'outcome', e.outcome,
        'request_id', e.request_id,
        'details', e.details
    )::text, 'UTF8')
$$;
-- +goose StatementEnd

-- Setzt Sequenz, ID, Zeit und Hashes. SECURITY DEFINER (Besitzer
-- daemonica_owner), weil die Anwendung den Kettenkopf nicht schreiben darf.
-- Der Besitzer unterliegt durch FORCE selbst RLS: Der Trigger sieht und
-- schreibt nur Kettenköpfe der Mandanten im signierten Kontext.
-- +goose StatementBegin
CREATE FUNCTION audit.chain_append() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    h audit.chain_heads;
BEGIN
    INSERT INTO audit.chain_heads (tenant_id, last_seq, last_hash)
    VALUES (NEW.tenant_id, 0, '\x0000000000000000000000000000000000000000000000000000000000000000'::bytea)
    ON CONFLICT (tenant_id) DO NOTHING;
    SELECT * INTO STRICT h FROM audit.chain_heads WHERE tenant_id = NEW.tenant_id FOR UPDATE;

    NEW.seq := h.last_seq + 1;
    NEW.id := gen_random_uuid();
    NEW.occurred_at := clock_timestamp();
    NEW.prev_hash := h.last_hash;
    NEW.hash := sha256(NEW.prev_hash || audit.canonical(NEW));

    UPDATE audit.chain_heads SET last_seq = NEW.seq, last_hash = NEW.hash WHERE tenant_id = NEW.tenant_id;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION audit.reject_change() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    RAISE EXCEPTION 'audit log is append-only' USING ERRCODE = 'insufficient_privilege';
END $$;
-- +goose StatementEnd

CREATE TRIGGER chain_append BEFORE INSERT ON audit.events
    FOR EACH ROW EXECUTE FUNCTION audit.chain_append();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE ON audit.events
    FOR EACH ROW EXECUTE FUNCTION audit.reject_change();
CREATE TRIGGER append_only_truncate BEFORE TRUNCATE ON audit.events
    FOR EACH STATEMENT EXECUTE FUNCTION audit.reject_change();
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE ON audit.chain_heads
    FOR EACH ROW WHEN (pg_trigger_depth() = 0) EXECUTE FUNCTION audit.reject_change();
CREATE TRIGGER append_only_truncate BEFORE TRUNCATE ON audit.chain_heads
    FOR EACH STATEMENT EXECUTE FUNCTION audit.reject_change();

-- Prüft die Kette eines Mandanten vollständig. Läuft mit den Rechten des
-- Aufrufers (RLS). Liefert die erste fehlerhafte Sequenznummer oder NULL.
-- +goose StatementBegin
CREATE FUNCTION audit.verify_chain(p_tenant uuid)
    RETURNS TABLE (checked bigint, first_bad_seq bigint, reason text)
    LANGUAGE plpgsql STABLE
    SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    e audit.events;
    expect_seq bigint := 1;
    prev bytea := '\x0000000000000000000000000000000000000000000000000000000000000000'::bytea;
    head audit.chain_heads;
BEGIN
    checked := 0;
    FOR e IN SELECT * FROM audit.events WHERE tenant_id = p_tenant ORDER BY seq LOOP
        IF e.seq <> expect_seq THEN
            first_bad_seq := expect_seq; reason := 'gap'; RETURN NEXT; RETURN;
        END IF;
        IF e.prev_hash <> prev THEN
            first_bad_seq := e.seq; reason := 'prev_hash'; RETURN NEXT; RETURN;
        END IF;
        IF e.hash <> sha256(e.prev_hash || audit.canonical(e)) THEN
            first_bad_seq := e.seq; reason := 'hash'; RETURN NEXT; RETURN;
        END IF;
        prev := e.hash;
        expect_seq := expect_seq + 1;
        checked := checked + 1;
    END LOOP;
    SELECT * INTO head FROM audit.chain_heads WHERE tenant_id = p_tenant;
    IF FOUND AND (head.last_seq <> checked OR head.last_hash <> prev) THEN
        first_bad_seq := checked + 1; reason := 'head'; RETURN NEXT; RETURN;
    END IF;
    RETURN NEXT;
END $$;
-- +goose StatementEnd

REVOKE ALL ON audit.events, audit.chain_heads FROM PUBLIC;
REVOKE ALL ON FUNCTION audit.canonical(audit.events), audit.chain_append(), audit.reject_change(),
    audit.verify_chain(uuid) FROM PUBLIC;
GRANT USAGE ON SCHEMA audit TO daemonica_app, daemonica_worker;
-- Nur fachliche Spalten sind einfügbar; seq, id, Zeit und Hashes setzt der Trigger.
GRANT INSERT (tenant_id, actor_type, actor_id, action, target_type, target_id, outcome, request_id, details)
    ON audit.events TO daemonica_app, daemonica_worker;
GRANT SELECT ON audit.events, audit.chain_heads TO daemonica_app, daemonica_worker;
GRANT EXECUTE ON FUNCTION audit.canonical(audit.events), audit.verify_chain(uuid)
    TO daemonica_app, daemonica_worker;

-- Die Worker-Rolle braucht den Tenant-Kontext wie die Anwendung.
GRANT USAGE ON SCHEMA core TO daemonica_worker;
GRANT SELECT ON core.tenants TO daemonica_worker;

RESET ROLE;
SET ROLE daemonica_ctx;
GRANT USAGE ON SCHEMA ctx TO daemonica_worker;
GRANT EXECUTE ON FUNCTION ctx.allowed_tenants() TO daemonica_worker;
RESET ROLE;

-- +goose Down
SET ROLE daemonica_ctx;
REVOKE EXECUTE ON FUNCTION ctx.allowed_tenants() FROM daemonica_worker;
REVOKE USAGE ON SCHEMA ctx FROM daemonica_worker;
RESET ROLE;
SET ROLE daemonica_owner;
REVOKE SELECT ON core.tenants FROM daemonica_worker;
REVOKE USAGE ON SCHEMA core FROM daemonica_worker;
RESET ROLE;
DROP SCHEMA audit CASCADE;
