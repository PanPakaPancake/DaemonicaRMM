-- +goose Up
-- Kapazitätsmessung (Phase-1-Vorarbeit, E-02/E-04): kompaktes Messwert-Format.
-- Eine Zeile je Gerät und Minute mit allen Sensorwerten als Array, dazu verdichtete
-- 5-Minuten- und Stundenwerte (Minimum, Maximum, Mittelwert je Sensor).
-- Aufbewahrung laut E-02: Rohwerte 48 h, 5-Minuten-Werte 30 Tage, Stundenwerte 13 Monate;
-- gelöscht wird durch Entfernen ganzer Partitionen. Lastmodell, kein beschlossenes Datenmodell.
SET ROLE daemonica_owner;

CREATE TABLE tm.samples_raw (
    tenant_id uuid NOT NULL,
    device_id uuid NOT NULL,
    ts        timestamptz NOT NULL,           -- Minute
    v         real[] NOT NULL,                -- Wert je Sensor (Index = Sensor-Nummer)
    PRIMARY KEY (tenant_id, device_id, ts),   -- doppelte Meldungen werden ignoriert
    FOREIGN KEY (tenant_id, device_id) REFERENCES q.devices (tenant_id, id)
) PARTITION BY RANGE (ts);

CREATE TABLE tm.samples_5m (
    tenant_id uuid NOT NULL,
    device_id uuid NOT NULL,
    bucket    timestamptz NOT NULL,
    vmin      real[] NOT NULL,
    vmax      real[] NOT NULL,
    vavg      real[] NOT NULL,
    n         smallint NOT NULL,              -- Anzahl Rohwerte im Intervall
    PRIMARY KEY (tenant_id, device_id, bucket),
    FOREIGN KEY (tenant_id, device_id) REFERENCES q.devices (tenant_id, id)
) PARTITION BY RANGE (bucket);

CREATE TABLE tm.samples_1h (
    tenant_id uuid NOT NULL,
    device_id uuid NOT NULL,
    bucket    timestamptz NOT NULL,
    vmin      real[] NOT NULL,
    vmax      real[] NOT NULL,
    vavg      real[] NOT NULL,
    n         smallint NOT NULL,
    PRIMARY KEY (tenant_id, device_id, bucket),
    FOREIGN KEY (tenant_id, device_id) REFERENCES q.devices (tenant_id, id)
) PARTITION BY RANGE (bucket);

ALTER TABLE tm.samples_raw ENABLE ROW LEVEL SECURITY;
ALTER TABLE tm.samples_raw FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tm.samples_raw
    USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));

ALTER TABLE tm.samples_5m ENABLE ROW LEVEL SECURITY;
ALTER TABLE tm.samples_5m FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tm.samples_5m
    USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));

ALTER TABLE tm.samples_1h ENABLE ROW LEVEL SECURITY;
ALTER TABLE tm.samples_1h FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tm.samples_1h
    USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))
    WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]));

REVOKE ALL ON tm.samples_raw, tm.samples_5m, tm.samples_1h FROM PUBLIC;
GRANT SELECT, INSERT ON tm.samples_raw, tm.samples_5m, tm.samples_1h TO daemonica_app;

RESET ROLE;

-- +goose Down
DROP TABLE tm.samples_1h, tm.samples_5m, tm.samples_raw;
