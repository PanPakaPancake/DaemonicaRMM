-- +goose Up
-- PoC C: drei logisch getrennte Queue-Domänen in PostgreSQL (ADR-0011):
--   q.outbox          Transactional Outbox (Domain Events)
--   q.jobs            interne Hintergrundjobs
--   q.agent_commands  Befehle an Agents
-- Alle Tabellen sind mandantengebunden und durch RLS geschützt (ADR-0022, Proposed).
-- Mandantenübergreifende Queue-Operationen (Abholen, Lease-Aufräumen, Ablauf) laufen
-- ausschließlich über SECURITY-DEFINER-Funktionen der Rolle daemonica_queue.
-- Die Worker-Rolle hat KEINEN direkten Tabellenzugriff auf die Queues.

CREATE SCHEMA q AUTHORIZATION daemonica_owner;

SET ROLE daemonica_ctx;
GRANT USAGE ON SCHEMA ctx TO daemonica_queue;
GRANT EXECUTE ON FUNCTION ctx.allowed_tenants() TO daemonica_queue;

SET ROLE daemonica_owner;
GRANT USAGE, CREATE ON SCHEMA q TO daemonica_queue;

CREATE TABLE q.tenants (id uuid PRIMARY KEY, name text NOT NULL);
CREATE TABLE q.devices (
    tenant_id uuid NOT NULL REFERENCES q.tenants (id),
    id        uuid NOT NULL,
    PRIMARY KEY (tenant_id, id)
);

-- ---------------------------------------------------------------- interne Jobs
CREATE TYPE q.job_status AS ENUM ('pending', 'running', 'succeeded', 'dead');
CREATE TABLE q.jobs (
    tenant_id       uuid NOT NULL REFERENCES q.tenants (id),
    id              uuid NOT NULL DEFAULT gen_random_uuid(),
    kind            text NOT NULL,
    payload         jsonb NOT NULL DEFAULT '{}',
    status          q.job_status NOT NULL DEFAULT 'pending',
    priority        smallint NOT NULL DEFAULT 100,
    run_at          timestamptz NOT NULL DEFAULT now(),
    attempts        int NOT NULL DEFAULT 0,
    max_attempts    int NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 100),
    backoff_base    interval NOT NULL DEFAULT '1 second',
    backoff_max     interval NOT NULL DEFAULT '1 hour',
    lease_token     uuid,
    lease_until     timestamptz,
    last_error      text,
    idempotency_key text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    finished_at     timestamptz,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, kind, idempotency_key)
);
CREATE INDEX jobs_ready ON q.jobs (priority, run_at) WHERE status = 'pending';
CREATE INDEX jobs_leased ON q.jobs (lease_until) WHERE status = 'running';

-- Wirkung eines Jobs (steht im PoC für "fachliche Änderung"); zählt Ausführungen.
CREATE TABLE q.job_effects (
    tenant_id uuid NOT NULL,
    job_id    uuid NOT NULL,
    worker    text NOT NULL,
    at        timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (tenant_id, job_id) REFERENCES q.jobs (tenant_id, id)
);

-- ---------------------------------------------------------------- Outbox
CREATE TABLE q.outbox (
    tenant_id    uuid NOT NULL REFERENCES q.tenants (id),
    id           uuid NOT NULL DEFAULT gen_random_uuid(),
    event_type   text NOT NULL,
    payload      jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_token  uuid,
    lease_until  timestamptz,
    published_at timestamptz,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX outbox_unpublished ON q.outbox (created_at) WHERE published_at IS NULL;

-- Empfängerseitige Deduplizierung (Inbox-Muster).
CREATE TABLE q.inbox (
    consumer     text NOT NULL,
    tenant_id    uuid NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (consumer, tenant_id, event_id)
);

-- ---------------------------------------------------------------- Agent-Befehle
-- unknown = zugestellt, aber bis zum Ablauf keine Rückmeldung: Ausführung ungewiss.
CREATE TYPE q.cmd_status AS ENUM ('queued', 'delivered', 'succeeded', 'failed', 'expired', 'unknown', 'cancelled');
CREATE TABLE q.agent_commands (
    tenant_id         uuid NOT NULL,
    id                uuid NOT NULL DEFAULT gen_random_uuid(),
    device_id         uuid NOT NULL,
    kind              text NOT NULL,
    payload           jsonb NOT NULL DEFAULT '{}',
    priority          smallint NOT NULL DEFAULT 100,
    status            q.cmd_status NOT NULL DEFAULT 'queued',
    not_before        timestamptz NOT NULL DEFAULT now(),
    expires_at        timestamptz NOT NULL,
    ack_timeout       interval NOT NULL DEFAULT '30 seconds',
    delivery_attempts int NOT NULL DEFAULT 0,
    delivered_at      timestamptz,
    redeliver_after   timestamptz,
    result            jsonb,
    finished_at       timestamptz,
    idempotency_key   text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, device_id, idempotency_key),
    FOREIGN KEY (tenant_id, device_id) REFERENCES q.devices (tenant_id, id),
    CHECK (expires_at > created_at)
);
CREATE INDEX commands_for_device ON q.agent_commands (tenant_id, device_id, priority, created_at)
    WHERE status IN ('queued', 'delivered');
CREATE INDEX commands_expiry ON q.agent_commands (expires_at) WHERE status IN ('queued', 'delivered');

-- ---------------------------------------------------------------- RLS
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['devices', 'jobs', 'job_effects', 'outbox', 'inbox', 'agent_commands'] LOOP
        EXECUTE format('ALTER TABLE q.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE q.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON q.%I
            USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
            WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))', t);
    END LOOP;
END $$;
-- +goose StatementEnd
ALTER TABLE q.tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE q.tenants FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON q.tenants USING (id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));

-- Nur die Queue-Funktionen (Rolle daemonica_queue) sehen Queue-Zeilen aller Mandanten.
CREATE POLICY queue_ops ON q.jobs           TO daemonica_queue USING (true) WITH CHECK (true);
CREATE POLICY queue_ops ON q.outbox         TO daemonica_queue USING (true) WITH CHECK (true);
CREATE POLICY queue_ops ON q.agent_commands TO daemonica_queue USING (true) WITH CHECK (true);

REVOKE ALL ON ALL TABLES IN SCHEMA q FROM PUBLIC;
GRANT USAGE ON SCHEMA q TO daemonica_app, daemonica_worker, daemonica_queue;
-- App: fachliche Zugriffe im Mandantenkontext.
GRANT SELECT ON q.tenants, q.devices TO daemonica_app;
GRANT SELECT, INSERT, UPDATE ON q.jobs, q.agent_commands TO daemonica_app;
GRANT SELECT, INSERT ON q.outbox TO daemonica_app;
-- Worker: nur die Wirkung der Jobs im Mandantenkontext und die Inbox; Queue nur per Funktion.
GRANT SELECT, INSERT ON q.job_effects, q.inbox TO daemonica_worker;
-- Queue-Rolle: nur was die Funktionen brauchen.
GRANT SELECT, UPDATE ON q.jobs, q.outbox, q.agent_commands TO daemonica_queue;

RESET ROLE;
SET ROLE daemonica_queue;

-- Jobs abholen: FOR NO KEY UPDATE SKIP LOCKED, neue Lease mit Fencing-Token.
-- +goose StatementBegin
CREATE FUNCTION q.claim_jobs(p_limit int, p_lease interval)
    RETURNS TABLE (tenant_id uuid, id uuid, kind text, attempts int, lease_token uuid)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF p_limit NOT BETWEEN 1 AND 1000 OR p_lease NOT BETWEEN interval '100 milliseconds' AND interval '1 hour' THEN
        RAISE EXCEPTION 'claim_jobs: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    RETURN QUERY
    WITH c AS (
        SELECT j.tenant_id, j.id FROM q.jobs j
        WHERE j.status = 'pending' AND j.run_at <= clock_timestamp()
        ORDER BY j.priority, j.run_at
        LIMIT p_limit
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE q.jobs j
       SET status = 'running', attempts = j.attempts + 1,
           lease_token = gen_random_uuid(), lease_until = clock_timestamp() + p_lease
      FROM c
     WHERE j.tenant_id = c.tenant_id AND j.id = c.id
    RETURNING j.tenant_id, j.id, j.kind, j.attempts, j.lease_token;
END $$;
-- +goose StatementEnd

-- Abschließen nur mit gültigem Lease-Token (Fencing). false = Lease verloren.
-- +goose StatementBegin
CREATE FUNCTION q.complete_job(p_tenant uuid, p_id uuid, p_token uuid)
    RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    UPDATE q.jobs SET status = 'succeeded', finished_at = clock_timestamp(),
                      lease_token = NULL, lease_until = NULL, last_error = NULL
     WHERE tenant_id = p_tenant AND id = p_id AND status = 'running' AND lease_token = p_token;
    RETURN FOUND;
END $$;
-- +goose StatementEnd

-- Fehler: Retry mit exponentiellem Backoff + Jitter oder Dead Letter. Liefert neuen Status.
-- +goose StatementBegin
CREATE FUNCTION q.fail_job(p_tenant uuid, p_id uuid, p_token uuid, p_error text)
    RETURNS q.job_status
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    st q.job_status;
BEGIN
    UPDATE q.jobs
       SET status = CASE WHEN attempts >= max_attempts THEN 'dead'::q.job_status ELSE 'pending'::q.job_status END,
           run_at = clock_timestamp() + least(backoff_base * power(2, attempts - 1), backoff_max) * (0.5 + random() / 2),
           finished_at = CASE WHEN attempts >= max_attempts THEN clock_timestamp() END,
           lease_token = NULL, lease_until = NULL, last_error = left(p_error, 2000)
     WHERE tenant_id = p_tenant AND id = p_id AND status = 'running' AND lease_token = p_token
    RETURNING status INTO st;
    RETURN st; -- NULL = Lease verloren
END $$;
-- +goose StatementEnd

-- Abgelaufene Leases (abgestürzte Worker) zurückgeben.
-- +goose StatementBegin
CREATE FUNCTION q.reap_expired_leases()
    RETURNS int
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE n int;
BEGIN
    WITH c AS (
        SELECT tenant_id, id FROM q.jobs
        WHERE status = 'running' AND lease_until < clock_timestamp()
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE q.jobs j
       SET status = CASE WHEN j.attempts >= j.max_attempts THEN 'dead'::q.job_status ELSE 'pending'::q.job_status END,
           run_at = clock_timestamp(), lease_token = NULL, lease_until = NULL,
           finished_at = CASE WHEN j.attempts >= j.max_attempts THEN clock_timestamp() END,
           last_error = 'lease expired'
      FROM c WHERE j.tenant_id = c.tenant_id AND j.id = c.id;
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END $$;
-- +goose StatementEnd

-- Outbox: Events abholen und bestätigen (at-least-once).
-- +goose StatementBegin
CREATE FUNCTION q.claim_outbox(p_limit int, p_lease interval)
    RETURNS TABLE (tenant_id uuid, id uuid, event_type text, payload jsonb, lease_token uuid)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    RETURN QUERY
    WITH c AS (
        SELECT o.tenant_id, o.id FROM q.outbox o
        WHERE o.published_at IS NULL AND (o.lease_until IS NULL OR o.lease_until < clock_timestamp())
        ORDER BY o.created_at
        LIMIT p_limit
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE q.outbox o SET lease_token = gen_random_uuid(), lease_until = clock_timestamp() + p_lease
      FROM c WHERE o.tenant_id = c.tenant_id AND o.id = c.id
    RETURNING o.tenant_id, o.id, o.event_type, o.payload, o.lease_token;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION q.ack_outbox(p_tenant uuid, p_id uuid, p_token uuid)
    RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    UPDATE q.outbox SET published_at = clock_timestamp(), lease_token = NULL, lease_until = NULL
     WHERE tenant_id = p_tenant AND id = p_id AND published_at IS NULL AND lease_token = p_token;
    RETURN FOUND;
END $$;
-- +goose StatementEnd

-- Agent-Befehle: Ablauf durchsetzen (Wartungsjob, mandantenübergreifend).
-- +goose StatementBegin
CREATE FUNCTION q.expire_commands()
    RETURNS int
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE n int;
BEGIN
    UPDATE q.agent_commands
       SET status = CASE WHEN status = 'delivered' THEN 'unknown'::q.cmd_status ELSE 'expired'::q.cmd_status END,
           finished_at = clock_timestamp()
     WHERE status IN ('queued', 'delivered') AND expires_at <= clock_timestamp();
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END $$;
-- +goose StatementEnd

REVOKE ALL ON ALL FUNCTIONS IN SCHEMA q FROM PUBLIC;
GRANT EXECUTE ON FUNCTION q.claim_jobs(int, interval), q.complete_job(uuid, uuid, uuid),
    q.fail_job(uuid, uuid, uuid, text), q.reap_expired_leases(),
    q.claim_outbox(int, interval), q.ack_outbox(uuid, uuid, uuid), q.expire_commands()
    TO daemonica_worker;

RESET ROLE;

-- +goose Down
DROP SCHEMA q CASCADE;
