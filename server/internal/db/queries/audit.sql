-- Audit-Log (Migration 00003). Läuft im signierten Tenant-Kontext.
-- seq, id, occurred_at und Hashes setzt der Datenbank-Trigger.

-- name: AppendAuditEvent :exec
INSERT INTO audit.events (tenant_id, actor_type, actor_id, action, target_type, target_id, outcome, request_id, details)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: ListAuditEvents :many
SELECT tenant_id, seq, id, occurred_at, actor_type, actor_id, action, target_type, target_id, outcome, request_id, details
FROM audit.events
WHERE tenant_id = $1 AND seq > sqlc.arg(after_seq)
ORDER BY seq
LIMIT sqlc.arg(max_rows);

-- name: VerifyAuditChain :one
SELECT v.checked::bigint AS checked, coalesce(v.first_bad_seq, 0)::bigint AS first_bad_seq,
       coalesce(v.reason, '')::text AS reason
FROM audit.verify_chain($1) AS v(checked, first_bad_seq, reason);
