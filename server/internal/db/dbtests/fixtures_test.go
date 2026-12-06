package dbtests

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

// signRaw signiert einen beliebigen Payload (für Tests mit gültiger Signatur
// und kaputtem Inhalt).
func signRaw(k tenantctx.Key, body string, _ uint32) string {
	signed := "v1." + k.ID + "." + hex.EncodeToString([]byte(body))
	m := hmac.New(sha256.New, k.Secret)
	m.Write([]byte(signed))
	return signed + "." + hex.EncodeToString(m.Sum(nil))
}

// fixtureSQL legt eine Beispiel-Fachstruktur an, wie spätere Module sie
// bauen: Gerätetabelle, nach Zeit partitionierte Ereignistabelle mit
// Composite FK und eine eng begrenzte Systemfunktion ohne Mandantenbezug.
const fixtureSQL = `
CREATE SCHEMA fx AUTHORIZATION daemonica_owner;
SET ROLE daemonica_owner;
CREATE TABLE fx.devices (
    tenant_id uuid NOT NULL REFERENCES core.tenants (id),
    id        uuid NOT NULL DEFAULT gen_random_uuid(),
    hostname  text NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
SELECT ctx.apply_tenant_rls('fx.devices');

CREATE TABLE fx.events (
    tenant_id  uuid NOT NULL,
    id         uuid NOT NULL DEFAULT gen_random_uuid(),
    device_id  uuid NOT NULL,
    at         timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, id, at),
    FOREIGN KEY (tenant_id, device_id) REFERENCES fx.devices (tenant_id, id)
) PARTITION BY RANGE (at);
SELECT ctx.apply_tenant_rls('fx.events');
CREATE TABLE fx.events_2026 PARTITION OF fx.events FOR VALUES FROM ('2026-01-01') TO ('2027-01-01');
SELECT ctx.apply_tenant_rls('fx.events_2026');
CREATE TABLE fx.events_2027 PARTITION OF fx.events FOR VALUES FROM ('2027-01-01') TO ('2028-01-01');
SELECT ctx.apply_tenant_rls('fx.events_2027');

GRANT USAGE ON SCHEMA fx TO daemonica_app, daemonica_system;
GRANT SELECT, INSERT, UPDATE, DELETE ON fx.devices, fx.events TO daemonica_app;

-- Systemjob-Muster: eigene Policy NUR für daemonica_system, eng auf abgelaufene Zeilen.
GRANT SELECT, DELETE ON fx.events TO daemonica_system;
CREATE POLICY system_purge ON fx.events FOR ALL TO daemonica_system USING (expires_at < now());
RESET ROLE;

SET ROLE daemonica_system;
CREATE FUNCTION sys.fx_purge_expired_events() RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
DECLARE n bigint;
BEGIN
    DELETE FROM fx.events WHERE expires_at < clock_timestamp();
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END $$;
REVOKE ALL ON FUNCTION sys.fx_purge_expired_events() FROM PUBLIC;
GRANT USAGE ON SCHEMA sys TO daemonica_app;
GRANT EXECUTE ON FUNCTION sys.fx_purge_expired_events() TO daemonica_app;
RESET ROLE;
`

type fixture struct {
	devA, devB string
}

// withFixture legt Mandanten, Fixture-Schema und je ein Gerät mit Ereignissen an.
func withFixture(t *testing.T) (*dbtest.Env, fixture) {
	t.Helper()
	e := dbtest.New(t)
	seedTenants(t, e)
	execAsMigrator(t, e, fixtureSQL)
	var f fixture
	for _, x := range []struct {
		tenant string
		dev    *string
	}{{tenantA, &f.devA}, {tenantB, &f.devB}} {
		err := e.Signer.InTx(bg, e.App, []string{x.tenant}, func(tx pgx.Tx) error {
			if err := tx.QueryRow(bg, "INSERT INTO fx.devices (tenant_id, hostname) VALUES ($1, 'pc') RETURNING id::text", x.tenant).Scan(x.dev); err != nil {
				return err
			}
			// Je Mandant: ein abgelaufenes Ereignis 2026, ein gültiges 2027.
			_, err := tx.Exec(bg, `INSERT INTO fx.events (tenant_id, device_id, at, expires_at) VALUES
				($1, $2, '2026-06-01', now() - interval '1 day'),
				($1, $2, '2027-06-01', now() + interval '1 day')`, x.tenant, *x.dev)
			return err
		})
		if err != nil {
			t.Fatal(fmt.Errorf("Fixture-Daten: %w", err))
		}
	}
	return e, f
}
