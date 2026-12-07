package dbtests

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/schemacheck"
)

// Negativtests der automatischen Schutzprüfung: jede typische Lücke muss
// erkannt werden. Jede Fixture läuft in einer Transaktion, die danach
// zurückgerollt wird.
func TestSchemaCheckDetectsViolations(t *testing.T) {
	e, _ := withFixture(t)

	// Ausgangslage: Fixture inklusive Systempolicy ist regelkonform.
	viol, err := schemacheck.Check(bg, e.Migrator)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range viol {
		t.Errorf("Fixture sollte regelkonform sein: %s", v)
	}

	cases := []struct {
		name, sql string
		rule, obj string
		asSuper   bool
	}{
		{"Tabelle ohne RLS", `CREATE TABLE fx.leak (tenant_id uuid NOT NULL, x int)`, "rls-enable", "fx.leak", false},
		{"ohne FORCE", `CREATE TABLE fx.leak (tenant_id uuid NOT NULL, x int);
			ALTER TABLE fx.leak ENABLE ROW LEVEL SECURITY;
			CREATE POLICY tenant_isolation ON fx.leak USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[])) WITH CHECK (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[]))`, "rls-force", "fx.leak", false},
		{"ohne Policy", `CREATE TABLE fx.leak (tenant_id uuid NOT NULL, x int);
			ALTER TABLE fx.leak ENABLE ROW LEVEL SECURITY; ALTER TABLE fx.leak FORCE ROW LEVEL SECURITY`, "policy-missing", "fx.leak", false},
		{"Policy ohne WITH CHECK auf Mandant", `CREATE TABLE fx.leak (tenant_id uuid NOT NULL, x int);
			ALTER TABLE fx.leak ENABLE ROW LEVEL SECURITY; ALTER TABLE fx.leak FORCE ROW LEVEL SECURITY;
			CREATE POLICY tenant_isolation ON fx.leak USING (tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[])) WITH CHECK (true)`, "policy-shape", "fx.leak / tenant_isolation", false},
		{"zusätzliche offene Policy", `CREATE POLICY open ON fx.devices USING (true)`, "policy-role", "fx.devices / open", false},
		{"offene Policy für die App", `CREATE POLICY app_all ON fx.devices TO daemonica_app USING (true)`, "policy-role", "fx.devices / app_all", false},
		{"FK ohne tenant_id", `ALTER TABLE fx.devices ADD CONSTRAINT dev_id_unique UNIQUE (id);
			CREATE TABLE fx.notes (tenant_id uuid NOT NULL, device_id uuid REFERENCES fx.devices (id));
			SELECT ctx.apply_tenant_rls('fx.notes')`, "fk-composite", "fx.notes / notes_device_id_fkey", false},
		{"globale Tabelle verweist auf Mandantendaten", `ALTER TABLE fx.devices ADD CONSTRAINT dev_id_unique UNIQUE (id);
			CREATE TABLE fx.global_ref (device_id uuid REFERENCES fx.devices (id))`, "fk-global-to-tenant", "fx.global_ref / global_ref_device_id_fkey", false},
		{"neue Partition ohne RLS", `CREATE TABLE fx.events_2028 PARTITION OF fx.events FOR VALUES FROM ('2028-01-01') TO ('2029-01-01')`, "rls-enable", "fx.events_2028", false},
		{"App darf Partition direkt lesen", `GRANT SELECT ON fx.events_2026 TO daemonica_app`, "app-privilege", "fx.events_2026", false},
		{"SECURITY DEFINER ohne search_path", `CREATE FUNCTION fx.bad() RETURNS int LANGUAGE sql SECURITY DEFINER AS $$ SELECT 1 $$;
			REVOKE ALL ON FUNCTION fx.bad() FROM PUBLIC`, "definer-search-path", "fx.bad()", false},
		{"SECURITY DEFINER für PUBLIC", `CREATE FUNCTION fx.bad() RETURNS int LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$ SELECT 1 $$`, "definer-public", "fx.bad()", false},
		{"Laufzeitrolle mit BYPASSRLS", `ALTER ROLE daemonica_app BYPASSRLS`, "role-attributes", "daemonica_app", true},
		{"Laufzeitrolle als Mitglied", `GRANT daemonica_owner TO daemonica_app`, "role-membership", "daemonica_app", true},
		{"Worker-Rolle als Mitglied", `GRANT daemonica_system TO daemonica_worker`, "role-membership", "daemonica_worker", true},
		{"Worker-Rolle mit BYPASSRLS", `ALTER ROLE daemonica_worker BYPASSRLS`, "role-attributes", "daemonica_worker", true},
		{"Worker darf Partition direkt lesen", `GRANT USAGE ON SCHEMA fx TO daemonica_worker; GRANT SELECT ON fx.events_2027 TO daemonica_worker`, "app-privilege", "fx.events_2027", false},
		{"Tabelle gehört dem Superuser", `CREATE TABLE fx.super_owned (x int)`, "owner-bypass", "fx.super_owned", true},
		{"SECURITY DEFINER des Superusers", `CREATE FUNCTION fx.su() RETURNS int LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$ SELECT 1 $$;
			REVOKE ALL ON FUNCTION fx.su() FROM PUBLIC`, "definer-owner", "fx.su()", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run := func(tx pgx.Tx) error {
				if _, err := tx.Exec(bg, c.sql); err != nil {
					return err
				}
				viol, err := schemacheck.Check(bg, tx)
				if err != nil {
					return err
				}
				for _, v := range viol {
					if v.Rule == c.rule && v.Object == c.obj {
						return nil
					}
				}
				var got []string
				for _, v := range viol {
					got = append(got, v.String())
				}
				t.Errorf("Regel %s für %s nicht erkannt; gefunden: %s", c.rule, c.obj, strings.Join(got, "; "))
				return nil
			}
			if c.asSuper {
				rollback(t, e, run)
			} else {
				asOwnerRollback(t, e, run)
			}
		})
	}
}

// rollback führt fn als Superuser aus und rollt danach zurück.
func rollback(t *testing.T, e *dbtest.Env, fn func(pgx.Tx) error) {
	t.Helper()
	// Einige Fälle ändern clusterweite Rollen (siehe dbtest.LockRoles).
	defer dbtest.LockRoles(t)()
	tx, err := e.Super.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(bg) }()
	if err := fn(tx); err != nil {
		t.Fatal(err)
	}
}
