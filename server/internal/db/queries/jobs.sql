-- Interne Jobs und Wartungsplan (Migration 00005).

-- name: EnqueueJob :one
-- Mit Idempotenzschlüssel: liefert bei einem Duplikat keine Zeile (pgx.ErrNoRows).
INSERT INTO jobs.jobs (tenant_id, kind, payload, priority, run_at, max_attempts, idempotency_key)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (tenant_id, kind, idempotency_key) DO NOTHING
RETURNING id;

-- name: GetJobByIdempotencyKey :one
SELECT id FROM jobs.jobs WHERE tenant_id = $1 AND kind = $2 AND idempotency_key = $3;

-- name: GetJob :one
SELECT tenant_id, id, kind, payload, status, priority, run_at, attempts, max_attempts, last_error,
       idempotency_key, created_at, finished_at
FROM jobs.jobs WHERE tenant_id = $1 AND id = $2;

-- name: ClaimJobs :many
SELECT c.tenant_id::uuid AS tenant_id, c.id::uuid AS id, c.kind::text AS kind, c.attempts::int AS attempts,
       c.lease_token::uuid AS lease_token
FROM sys.claim_jobs(sqlc.arg(kinds)::text[], sqlc.arg(max_rows)::int, sqlc.arg(lease)::interval)
     AS c(tenant_id, id, kind, attempts, lease_token);

-- name: CompleteJob :one
SELECT sys.complete_job($1, $2, $3)::boolean AS ok;

-- name: FailJob :one
-- '' = Lease verloren.
SELECT coalesce(sys.fail_job($1, $2, $3, sqlc.arg(error_text)::text, sqlc.arg(permanent)::boolean)::text, '')::text AS status;

-- name: ExtendJobLease :one
SELECT sys.extend_job_lease($1, $2, $3, sqlc.arg(lease)::interval)::boolean AS ok;

-- name: ReapExpiredJobLeases :one
SELECT sys.reap_expired_job_leases()::bigint AS reaped;

-- name: PurgeFinishedJobs :one
SELECT sys.purge_finished_jobs(sqlc.arg(succeeded_older_than)::interval, sqlc.arg(dead_older_than)::interval)::bigint AS purged;

-- name: ClaimDueSchedules :many
SELECT s.name::text AS name FROM sys.claim_due_schedules(sqlc.arg(names)::text[]) AS s(name);
