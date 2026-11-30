-- +goose Up
-- PoC F: Monitoring-Messwerte für den Lasttest. Natives Range-Partitioning nach Zeit
-- (CLAUDE.md Abschnitt 2), RLS wie alle mandantengebundenen Tabellen, Composite-FK
-- auf das Gerät. Schema ist ein Lastmodell, kein beschlossenes Datenmodell.
CREATE SCHEMA tm AUTHORIZATION daemonica_owner;

SET ROLE daemonica_owner;

CREATE TABLE tm.metrics (
    tenant_id uuid NOT NULL,
    device_id uuid NOT NULL,
    ts        timestamptz NOT NULL,
    sensor    smallint NOT NULL,
    value     double precision NOT NULL,
    FOREIGN KEY (tenant_id, device_id) REFERENCES q.devices (tenant_id, id)
) PARTITION BY RANGE (ts);
CREATE INDEX metrics_device_ts ON tm.metrics (tenant_id, device_id, ts);

ALTER TABLE tm.metrics ENABLE ROW LEVEL SECURITY;
ALTER TABLE tm.metrics FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tm.metrics
    USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));

REVOKE ALL ON tm.metrics FROM PUBLIC;
GRANT USAGE ON SCHEMA tm TO daemonica_app;
GRANT SELECT, INSERT ON tm.metrics TO daemonica_app;

RESET ROLE;

-- +goose Down
DROP SCHEMA tm CASCADE;
