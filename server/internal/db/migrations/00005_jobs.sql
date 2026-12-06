-- +goose Up
-- Interne Hintergrundjobs und zeitgesteuerte Wartung (Phase 1 / M4, ADR-0011,
-- Muster aus PoC C). Logisch getrennt von Outbox (events) und der späteren
-- Agent-Befehlsqueue (M7).
--
-- * Jobs sind mandantengebunden. Abholen, Abschließen, Fehlschlag,
--   Lease-Verlängerung und Aufräumen laufen nur über sys-Funktionen der Rolle
--   daemonica_system; die Worker-Rolle hat keinen schreibenden Zugriff.
-- * Lease mit Fencing-Token: sys.complete_job läuft in derselben Transaktion
--   wie die Wirkung des Jobs. Hat der Worker die Lease verloren, liefert die
--   Funktion false, und die Wirkung wird zurückgerollt.
-- * FOR NO KEY UPDATE SKIP LOCKED (Befund PoC C: FOR UPDATE kollidiert mit
--   Fremdschlüsselprüfungen).
-- * Wartungsaufgaben ohne Mandantenbezug laufen über jobs.schedules, nicht
--   über externen Cron.

CREATE SCHEMA jobs AUTHORIZATION daemonica_owner;

SET ROLE daemonica_owner;

CREATE TYPE jobs.job_status AS ENUM ('pending', 'running', 'succeeded', 'dead');

CREATE TABLE jobs.jobs (
    tenant_id       uuid NOT NULL REFERENCES core.tenants (id),
    id              uuid NOT NULL DEFAULT gen_random_uuid(),
    kind            text NOT NULL CHECK (char_length(kind) <= 100
                                         AND kind ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$'),
    payload         jsonb NOT NULL DEFAULT '{}'::jsonb
                    CHECK (jsonb_typeof(payload) = 'object' AND octet_length(payload::text) <= 65536),
    status          jobs.job_status NOT NULL DEFAULT 'pending',
    priority        smallint NOT NULL DEFAULT 100 CHECK (priority BETWEEN 0 AND 1000),
    run_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
    attempts        int NOT NULL DEFAULT 0,
    max_attempts    int NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 100),
    lease_token     uuid,
    lease_until     timestamptz,
    last_error      text CHECK (char_length(last_error) <= 2000),
    idempotency_key text CHECK (char_length(idempotency_key) BETWEEN 1 AND 200),
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    finished_at     timestamptz,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, kind, idempotency_key)
);
SELECT ctx.apply_tenant_rls('jobs.jobs');
-- Abhol- und Wartungsindizes über alle Mandanten (nur für sys-Funktionen).
CREATE INDEX jobs_ready ON jobs.jobs (priority, run_at) WHERE status = 'pending';
CREATE INDEX jobs_leased ON jobs.jobs (lease_until) WHERE status = 'running';
CREATE INDEX jobs_finished ON jobs.jobs (finished_at) WHERE status IN ('succeeded', 'dead');
CREATE INDEX jobs_by_tenant ON jobs.jobs (tenant_id, status, created_at);

-- Zeitgesteuerte Wartungsaufgaben (global, ohne Mandantenbezug). Der Name
-- verweist auf eine im Worker registrierte Aufgabe; es gibt keine frei
-- konfigurierbaren Befehle.
CREATE TABLE jobs.schedules (
    name        text PRIMARY KEY CHECK (name ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$'),
    every       interval NOT NULL CHECK (every BETWEEN interval '10 seconds' AND interval '7 days'),
    next_run_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    last_run_at timestamptz
);
INSERT INTO jobs.schedules (name, every) VALUES
    ('jobs.reap_expired_leases', interval '30 seconds'),
    ('jobs.purge_finished', interval '1 hour'),
    ('events.purge', interval '1 hour');

REVOKE ALL ON jobs.jobs, jobs.schedules FROM PUBLIC;
GRANT USAGE ON SCHEMA jobs TO daemonica_app, daemonica_worker, daemonica_system;
-- Anwendung und Worker: Jobs einstellen und im Tenant-Kontext lesen.
GRANT INSERT (tenant_id, kind, payload, priority, run_at, max_attempts, idempotency_key)
    ON jobs.jobs TO daemonica_app, daemonica_worker;
GRANT SELECT ON jobs.jobs TO daemonica_app, daemonica_worker;

-- Systemrolle: keine Spalte payload.
GRANT SELECT (tenant_id, id, kind, status, priority, run_at, attempts, max_attempts, lease_token,
              lease_until, finished_at),
      UPDATE (status, run_at, attempts, lease_token, lease_until, last_error, finished_at),
      DELETE
    ON jobs.jobs TO daemonica_system;
GRANT SELECT, UPDATE (next_run_at, last_run_at) ON jobs.schedules TO daemonica_system;
CREATE POLICY system_queue ON jobs.jobs FOR SELECT TO daemonica_system USING (true);
CREATE POLICY system_queue_update ON jobs.jobs FOR UPDATE TO daemonica_system
    USING (status IN ('pending', 'running')) WITH CHECK (true);
CREATE POLICY system_purge ON jobs.jobs FOR DELETE TO daemonica_system
    USING (status IN ('succeeded', 'dead'));

RESET ROLE;
SET ROLE daemonica_system;

-- Jobs der angegebenen Arten abholen (nur Arten, für die der Worker einen
-- Handler hat). Liefert keine Nutzdaten.
-- +goose StatementBegin
CREATE FUNCTION sys.claim_jobs(p_kinds text[], p_limit int, p_lease interval)
    RETURNS TABLE (tenant_id uuid, id uuid, kind text, attempts int, lease_token uuid)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF p_kinds IS NULL OR cardinality(p_kinds) NOT BETWEEN 1 AND 1000
       OR p_limit IS NULL OR p_limit NOT BETWEEN 1 AND 1000
       OR p_lease IS NULL OR p_lease NOT BETWEEN interval '1 second' AND interval '1 hour' THEN
        RAISE EXCEPTION 'claim_jobs: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    RETURN QUERY
    WITH c AS (
        SELECT j.tenant_id, j.id FROM jobs.jobs j
        WHERE j.status = 'pending' AND j.run_at <= clock_timestamp() AND j.kind = ANY (p_kinds)
        ORDER BY j.priority, j.run_at
        LIMIT p_limit
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE jobs.jobs j
       SET status = 'running', attempts = j.attempts + 1,
           lease_token = gen_random_uuid(), lease_until = clock_timestamp() + p_lease
      FROM c WHERE j.tenant_id = c.tenant_id AND j.id = c.id
    RETURNING j.tenant_id, j.id, j.kind, j.attempts, j.lease_token;
END $$;
-- +goose StatementEnd

-- Abschluss nur mit gültigem Lease-Token (Fencing). Muss in derselben
-- Transaktion laufen wie die Wirkung des Jobs. false = Lease verloren.
-- +goose StatementBegin
CREATE FUNCTION sys.complete_job(p_tenant uuid, p_id uuid, p_token uuid)
    RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    UPDATE jobs.jobs SET status = 'succeeded', finished_at = clock_timestamp(),
                         lease_token = NULL, lease_until = NULL, last_error = NULL
     WHERE tenant_id = p_tenant AND id = p_id AND status = 'running' AND lease_token = p_token
       AND lease_until > clock_timestamp();
    RETURN FOUND;
END $$;
-- +goose StatementEnd

-- Fehlschlag: Retry mit exponentiellem Backoff und Jitter (1 s bis 1 h) oder
-- dead nach max_attempts bzw. sofort bei p_permanent. Liefert den neuen Status
-- oder NULL (Lease verloren).
-- +goose StatementBegin
CREATE FUNCTION sys.fail_job(p_tenant uuid, p_id uuid, p_token uuid, p_error text, p_permanent boolean)
    RETURNS jobs.job_status
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    st jobs.job_status;
BEGIN
    UPDATE jobs.jobs
       SET status = CASE WHEN p_permanent OR attempts >= max_attempts THEN 'dead'::jobs.job_status
                         ELSE 'pending'::jobs.job_status END,
           run_at = clock_timestamp()
                    + least(interval '1 second' * power(2, least(attempts - 1, 12)), interval '1 hour')
                    * (0.5 + random() / 2),
           finished_at = CASE WHEN p_permanent OR attempts >= max_attempts THEN clock_timestamp() END,
           lease_token = NULL, lease_until = NULL, last_error = left(p_error, 2000)
     WHERE tenant_id = p_tenant AND id = p_id AND status = 'running' AND lease_token = p_token
    RETURNING status INTO st;
    RETURN st;
END $$;
-- +goose StatementEnd

-- Lease eines laufenden Jobs verlängern (Heartbeat für lange Jobs, R-014).
-- +goose StatementBegin
CREATE FUNCTION sys.extend_job_lease(p_tenant uuid, p_id uuid, p_token uuid, p_lease interval)
    RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF p_lease IS NULL OR p_lease NOT BETWEEN interval '1 second' AND interval '1 hour' THEN
        RAISE EXCEPTION 'extend_job_lease: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    UPDATE jobs.jobs SET lease_until = clock_timestamp() + p_lease
     WHERE tenant_id = p_tenant AND id = p_id AND status = 'running' AND lease_token = p_token
       AND lease_until > clock_timestamp();
    RETURN FOUND;
END $$;
-- +goose StatementEnd

-- Abgelaufene Leases (abgestürzte oder hängende Worker) zurückgeben.
-- +goose StatementBegin
CREATE FUNCTION sys.reap_expired_job_leases()
    RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    n bigint;
BEGIN
    WITH c AS (
        SELECT j.tenant_id, j.id FROM jobs.jobs j
        WHERE j.status = 'running' AND j.lease_until < clock_timestamp()
        LIMIT 10000
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE jobs.jobs j
       SET status = CASE WHEN j.attempts >= j.max_attempts THEN 'dead'::jobs.job_status
                         ELSE 'pending'::jobs.job_status END,
           run_at = clock_timestamp(), lease_token = NULL, lease_until = NULL,
           finished_at = CASE WHEN j.attempts >= j.max_attempts THEN clock_timestamp() END,
           last_error = 'lease expired'
      FROM c WHERE j.tenant_id = c.tenant_id AND j.id = c.id;
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END $$;
-- +goose StatementEnd

-- Erledigte Jobs nach Ablauf der Aufbewahrung löschen (Untergrenze 1 Tag).
-- +goose StatementBegin
CREATE FUNCTION sys.purge_finished_jobs(p_succeeded_older_than interval, p_dead_older_than interval)
    RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE
    n bigint;
BEGIN
    IF p_succeeded_older_than IS NULL OR p_succeeded_older_than < interval '1 day'
       OR p_dead_older_than IS NULL OR p_dead_older_than < interval '7 days' THEN
        RAISE EXCEPTION 'purge_finished_jobs: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    DELETE FROM jobs.jobs
     WHERE (status = 'succeeded' AND finished_at < clock_timestamp() - p_succeeded_older_than)
        OR (status = 'dead' AND finished_at < clock_timestamp() - p_dead_older_than);
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END $$;
-- +goose StatementEnd

-- Fällige Wartungsaufgaben abholen. Jede fällige Aufgabe bekommt genau ein
-- Worker; der nächste Termin wird sofort gesetzt (höchstens ein Lauf je
-- Intervall, auch bei mehreren Workern). Aufgaben müssen idempotent sein.
-- +goose StatementBegin
CREATE FUNCTION sys.claim_due_schedules(p_names text[])
    RETURNS SETOF text
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF p_names IS NULL OR cardinality(p_names) > 100 THEN
        RAISE EXCEPTION 'claim_due_schedules: invalid arguments' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    RETURN QUERY
    WITH c AS (
        SELECT s.name FROM jobs.schedules s
        WHERE s.name = ANY (p_names) AND s.next_run_at <= clock_timestamp()
        FOR NO KEY UPDATE SKIP LOCKED
    )
    UPDATE jobs.schedules s
       SET last_run_at = clock_timestamp(), next_run_at = clock_timestamp() + s.every
      FROM c WHERE s.name = c.name
    RETURNING s.name;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION sys.claim_jobs(text[], int, interval), sys.complete_job(uuid, uuid, uuid),
    sys.fail_job(uuid, uuid, uuid, text, boolean), sys.extend_job_lease(uuid, uuid, uuid, interval),
    sys.reap_expired_job_leases(), sys.purge_finished_jobs(interval, interval),
    sys.claim_due_schedules(text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sys.claim_jobs(text[], int, interval), sys.complete_job(uuid, uuid, uuid),
    sys.fail_job(uuid, uuid, uuid, text, boolean), sys.extend_job_lease(uuid, uuid, uuid, interval),
    sys.reap_expired_job_leases(), sys.purge_finished_jobs(interval, interval),
    sys.claim_due_schedules(text[]) TO daemonica_worker;

RESET ROLE;

-- +goose Down
DROP FUNCTION sys.claim_due_schedules(text[]);
DROP FUNCTION sys.purge_finished_jobs(interval, interval);
DROP FUNCTION sys.reap_expired_job_leases();
DROP FUNCTION sys.extend_job_lease(uuid, uuid, uuid, interval);
DROP FUNCTION sys.fail_job(uuid, uuid, uuid, text, boolean);
DROP FUNCTION sys.complete_job(uuid, uuid, uuid);
DROP FUNCTION sys.claim_jobs(text[], int, interval);
DROP SCHEMA jobs CASCADE;
