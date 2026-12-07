-- Transactional Outbox (Migration 00004).

-- name: InsertOutboxEvent :one
INSERT INTO events.outbox (tenant_id, event_type, payload) VALUES ($1, $2, $3)
RETURNING id;

-- name: GetOutboxPayload :one
-- Im Tenant-Kontext des Events (Worker-Rolle).
SELECT payload, created_at FROM events.outbox WHERE tenant_id = $1 AND id = $2;

-- name: MarkInboxProcessed :execrows
-- 0 Zeilen = dieser Empfänger hat das Event schon verarbeitet.
INSERT INTO events.inbox (tenant_id, consumer, event_id) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: ClaimOutbox :many
SELECT c.tenant_id::uuid AS tenant_id, c.id::uuid AS id, c.event_type::text AS event_type,
       c.attempts::int AS attempts, c.lease_token::uuid AS lease_token
FROM sys.claim_outbox(sqlc.arg(max_rows)::int, sqlc.arg(lease)::interval)
     AS c(tenant_id, id, event_type, attempts, lease_token);

-- name: AckOutbox :one
SELECT sys.ack_outbox($1, $2, $3)::boolean AS ok;

-- name: NackOutbox :one
-- '' = Lease verloren.
SELECT coalesce(sys.nack_outbox($1, $2, $3, sqlc.arg(error_text)::text), '')::text AS result;

-- name: PurgeOutbox :one
SELECT sys.purge_outbox(sqlc.arg(published_older_than)::interval, sqlc.arg(dead_older_than)::interval)::bigint AS purged;
