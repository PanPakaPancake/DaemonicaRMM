-- MFA (Migration 00007): TOTP und Wiederherstellungscodes. Alle Abfragen
-- laufen in einer Transaktion mit dem Kontext des MSP-Mandanten (Audit).

-- name: GetUserForMFA :one
-- Sperrt die Benutzerzeile: MFA-Fehlversuche zählen wie Passwort-
-- Fehlversuche (D-12), parallele Versuche laufen nacheinander.
SELECT id, status, mfa_required, failed_count, failed_since, locked_until,
       clock_timestamp()::timestamptz AS db_now
FROM iam.users WHERE id = $1
FOR NO KEY UPDATE;

-- name: ResetLoginFailures :exec
UPDATE iam.users
   SET failed_count = 0, failed_since = NULL, locked_until = NULL, updated_at = clock_timestamp()
 WHERE id = $1;

-- name: GetMFAStatus :one
SELECT EXISTS (SELECT 1 FROM iam.mfa_totp t WHERE t.user_id = $1 AND t.confirmed_at IS NOT NULL) AS totp,
       (SELECT count(*) FROM iam.recovery_codes r WHERE r.user_id = $1 AND r.used_at IS NULL)::int AS recovery_remaining;

-- name: GetTOTP :one
-- pending_fresh: eine unbestätigte Einrichtung gilt 10 Minuten.
SELECT secret_sealed, confirmed_at, last_step,
       created_at > clock_timestamp() - interval '10 minutes' AS pending_fresh
FROM iam.mfa_totp WHERE user_id = $1
FOR UPDATE;

-- name: StartTOTPEnrollment :execrows
-- Legt eine unbestätigte Einrichtung an oder ersetzt eine unbestätigte.
-- Eine bestätigte bleibt unverändert (0 Zeilen).
INSERT INTO iam.mfa_totp (user_id, secret_sealed) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE
   SET secret_sealed = excluded.secret_sealed, created_at = clock_timestamp(), last_step = 0
 WHERE iam.mfa_totp.confirmed_at IS NULL;

-- name: ConfirmTOTP :exec
UPDATE iam.mfa_totp SET confirmed_at = clock_timestamp(), last_step = $2
 WHERE user_id = $1 AND confirmed_at IS NULL;

-- name: SetTOTPStep :exec
UPDATE iam.mfa_totp SET last_step = $2 WHERE user_id = $1 AND last_step < $2;

-- name: DeleteTOTP :execrows
DELETE FROM iam.mfa_totp WHERE user_id = $1;

-- name: DeleteRecoveryCodes :execrows
DELETE FROM iam.recovery_codes WHERE user_id = $1;

-- name: InsertRecoveryCodes :execrows
INSERT INTO iam.recovery_codes (user_id, code_digest)
SELECT sqlc.arg(user_id), d FROM unnest(sqlc.arg(digests)::bytea[]) AS d;

-- name: UseRecoveryCode :execrows
UPDATE iam.recovery_codes SET used_at = clock_timestamp()
 WHERE user_id = $1 AND code_digest = $2 AND used_at IS NULL;

-- name: MarkSessionMFA :one
-- Vermerkt eine erfolgreiche MFA in der Sitzung (auch für Step-up).
UPDATE iam.sessions SET mfa_at = clock_timestamp()
 WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL
RETURNING mfa_at;

-- name: RenewSessionDigest :execrows
-- Neues Token nach abgeschlossener MFA; das alte gilt sofort nicht mehr.
UPDATE iam.sessions SET token_digest = $3
 WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL;
