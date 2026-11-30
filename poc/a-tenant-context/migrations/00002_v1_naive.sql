-- +goose Up
-- Variante 1: Tenant-ID in einer frei setzbaren Sessionvariable.
-- Dient nur als Basislinie; die Tests zeigen, dass eine SQL-Injection sie aushebeln kann.
SET ROLE daemonica_owner;

CREATE TABLE v1.tenants (
    id   uuid PRIMARY KEY,
    name text NOT NULL
);
CREATE TABLE v1.devices (
    tenant_id uuid NOT NULL REFERENCES v1.tenants (id),
    id        uuid NOT NULL DEFAULT gen_random_uuid(),
    hostname  text NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE TABLE v1.jobs (
    tenant_id uuid NOT NULL,
    id        uuid NOT NULL DEFAULT gen_random_uuid(),
    device_id uuid NOT NULL,
    action    text NOT NULL,
    PRIMARY KEY (tenant_id, id),
    -- Composite FK: ein Job kann nur auf ein Gerät DESSELBEN Mandanten zeigen.
    FOREIGN KEY (tenant_id, device_id) REFERENCES v1.devices (tenant_id, id)
);

CREATE FUNCTION v1.current_tenant() RETURNS uuid
    LANGUAGE sql STABLE
    AS $$ SELECT NULLIF(current_setting('daemonica.tenant_id', true), '')::uuid $$;

ALTER TABLE v1.tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE v1.tenants FORCE ROW LEVEL SECURITY;
ALTER TABLE v1.devices ENABLE ROW LEVEL SECURITY;
ALTER TABLE v1.devices FORCE ROW LEVEL SECURITY;
ALTER TABLE v1.jobs    ENABLE ROW LEVEL SECURITY;
ALTER TABLE v1.jobs    FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON v1.tenants
    USING (id = (SELECT v1.current_tenant()))
    WITH CHECK (id = (SELECT v1.current_tenant()));
CREATE POLICY tenant_isolation ON v1.devices
    USING (tenant_id = (SELECT v1.current_tenant()))
    WITH CHECK (tenant_id = (SELECT v1.current_tenant()));
CREATE POLICY tenant_isolation ON v1.jobs
    USING (tenant_id = (SELECT v1.current_tenant()))
    WITH CHECK (tenant_id = (SELECT v1.current_tenant()));

REVOKE ALL ON ALL TABLES IN SCHEMA v1 FROM PUBLIC;
GRANT USAGE ON SCHEMA v1 TO daemonica_app;
GRANT SELECT ON v1.tenants TO daemonica_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON v1.devices, v1.jobs TO daemonica_app;
GRANT EXECUTE ON FUNCTION v1.current_tenant() TO daemonica_app;

RESET ROLE;

-- +goose Down
DROP TABLE v1.jobs, v1.devices, v1.tenants;
DROP FUNCTION v1.current_tenant();
