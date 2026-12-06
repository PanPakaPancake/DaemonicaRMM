-- Abfragen auf core.tenants. Alle laufen im signierten Tenant-Kontext
-- (tenantctx.Signer.InTx); RLS filtert zusätzlich zur Anwendungsautorisierung.
-- Bewusst ohne WHERE tenant_id = ... als einziger Schutz: die Datenbank
-- erzwingt die Trennung selbst.

-- name: CreateTenant :one
INSERT INTO core.tenants (id, name) VALUES ($1, $2)
RETURNING id, name, created_at, updated_at;

-- name: GetTenant :one
SELECT id, name, created_at, updated_at FROM core.tenants WHERE id = $1;

-- name: ListTenants :many
SELECT id, name, created_at, updated_at FROM core.tenants ORDER BY name, id;

-- name: RenameTenant :execrows
UPDATE core.tenants SET name = $2, updated_at = now() WHERE id = $1;
