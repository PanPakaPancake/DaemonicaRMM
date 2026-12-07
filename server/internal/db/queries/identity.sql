-- Identity & Access (Migration 00006). Benutzer, Sitzungen und Einmal-Codes
-- sind global; Abfragen laufen trotzdem in einer Transaktion mit
-- Tenant-Kontext (MSP-Mandant), damit Audit-Einträge in derselben
-- Transaktion geschrieben werden.

-- name: MSPTenantID :one
SELECT coalesce(sys.msp_tenant_id()::text, '')::text AS id;

-- name: CountUsers :one
SELECT count(*) FROM iam.users;

-- name: CreateMSPTenant :exec
INSERT INTO core.tenants (id, name, kind) VALUES ($1, $2, 'msp');

-- name: CreateUser :one
INSERT INTO iam.users (login, display_name, kind, msp_role, password_hash, password_changed_at, mfa_required)
VALUES ($1, $2, $3, $4, $5, clock_timestamp(), $6)
RETURNING id;

-- name: GetUserForLogin :one
-- Sperrt die Zeile: parallele Anmeldeversuche für dasselbe Konto laufen
-- nacheinander, der Fehlversuchszähler bleibt korrekt.
SELECT id, login, display_name, kind, msp_role, status, password_hash, mfa_required,
       failed_count, failed_since, locked_until, clock_timestamp()::timestamptz AS db_now,
       EXISTS (SELECT 1 FROM iam.mfa_totp t WHERE t.user_id = iam.users.id AND t.confirmed_at IS NOT NULL) AS has_mfa
FROM iam.users WHERE login = $1
FOR NO KEY UPDATE;

-- name: DBNow :one
SELECT clock_timestamp()::timestamptz AS db_now;

-- name: GetUserByID :one
SELECT id, login, display_name, kind, msp_role, status, mfa_required, password_changed_at, last_login_at, created_at
FROM iam.users WHERE id = $1;

-- name: RecordLoginFailure :exec
UPDATE iam.users
   SET failed_count = sqlc.arg(failed_count), failed_since = sqlc.arg(failed_since),
       locked_until = sqlc.narg(locked_until), updated_at = clock_timestamp()
 WHERE id = sqlc.arg(id);

-- name: RecordLoginSuccess :exec
UPDATE iam.users
   SET failed_count = 0, failed_since = NULL, locked_until = NULL,
       last_login_at = clock_timestamp(), updated_at = clock_timestamp(),
       password_hash = coalesce(sqlc.narg(new_hash), password_hash)
 WHERE id = sqlc.arg(id);

-- name: StoreNewHash :exec
UPDATE iam.users
   SET password_hash = $2, password_changed_at = clock_timestamp(), updated_at = clock_timestamp()
 WHERE id = $1;

-- name: CreateSession :one
-- Zeiten nach der Datenbankuhr, damit Anlegen und Prüfen dieselbe Uhr nutzen.
INSERT INTO iam.sessions (user_id, token_digest, idle_expires_at, expires_at, client)
VALUES (sqlc.arg(user_id), sqlc.arg(token_digest),
        clock_timestamp() + sqlc.arg(idle)::interval, clock_timestamp() + sqlc.arg(max_age)::interval,
        sqlc.narg(client))
RETURNING id, created_at, idle_expires_at, expires_at;

-- name: GetActiveSessionByDigest :one
-- Nur gültige, nicht widerrufene Sitzungen eines aktiven Benutzers.
SELECT s.id, s.user_id, s.created_at, s.last_seen_at, s.idle_expires_at, s.expires_at, s.mfa_at,
       u.login, u.display_name, u.kind, u.msp_role, u.mfa_required,
       EXISTS (SELECT 1 FROM iam.mfa_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL) AS has_mfa
FROM iam.sessions s
JOIN iam.users u ON u.id = s.user_id
WHERE s.token_digest = $1
  AND s.revoked_at IS NULL
  AND s.expires_at > clock_timestamp()
  AND s.idle_expires_at > clock_timestamp()
  AND u.status = 'active';

-- name: TouchSession :one
-- Verlängert den Leerlauf-Ablauf (höchstens bis zum absoluten Ende).
UPDATE iam.sessions
   SET last_seen_at = clock_timestamp(),
       idle_expires_at = least(clock_timestamp() + sqlc.arg(idle)::interval, expires_at)
 WHERE id = sqlc.arg(id) AND revoked_at IS NULL
RETURNING idle_expires_at;

-- name: RevokeSession :execrows
UPDATE iam.sessions SET revoked_at = clock_timestamp(), revoke_reason = $3
 WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: RevokeUserSessions :execrows
-- Alle Sitzungen eines Benutzers widerrufen, optional außer einer.
UPDATE iam.sessions SET revoked_at = clock_timestamp(), revoke_reason = sqlc.arg(reason)
 WHERE user_id = sqlc.arg(user_id) AND revoked_at IS NULL
   AND id IS DISTINCT FROM sqlc.narg(except_id);

-- name: ListUserSessions :many
SELECT id, created_at, last_seen_at, idle_expires_at, expires_at, mfa_at, revoked_at, revoke_reason, client
FROM iam.sessions
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT 200;

-- name: CreateOneTimeCode :one
INSERT INTO iam.one_time_tokens (purpose, user_id, token_digest, expires_at)
VALUES (sqlc.arg(purpose), sqlc.narg(user_id), sqlc.arg(token_digest), clock_timestamp() + sqlc.arg(ttl)::interval)
RETURNING id, expires_at;

-- name: ExpireOpenSetupCodes :exec
UPDATE iam.one_time_tokens SET used_at = clock_timestamp()
 WHERE purpose = 'setup' AND used_at IS NULL;

-- name: UseOneTimeCode :one
-- Verbraucht ein gültiges Token genau einmal.
UPDATE iam.one_time_tokens SET used_at = clock_timestamp()
 WHERE token_digest = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > clock_timestamp()
RETURNING id, user_id;

-- name: PurgeIdentity :one
SELECT sys.purge_identity(sqlc.arg(keep)::interval)::bigint AS purged;
