package dbtests

import (
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/schemacheck"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

func TestFreshSchemaPassesSchemaCheck(t *testing.T) {
	e := dbtest.New(t)
	v, err := schemacheck.Check(bg, e.Migrator)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range v {
		t.Error(x)
	}
}

func TestRuntimeRoleHasNoBypassAndNoMemberships(t *testing.T) {
	e := dbtest.New(t)
	var super, bypass, createRole, createDB, inherit bool
	var memberships int
	err := e.App.QueryRow(bg, `SELECT rolsuper, rolbypassrls, rolcreaterole, rolcreatedb, rolinherit,
		(SELECT count(*) FROM pg_auth_members m WHERE m.member = r.oid)
		FROM pg_roles r WHERE rolname = current_user`).Scan(&super, &bypass, &createRole, &createDB, &inherit, &memberships)
	if err != nil {
		t.Fatal(err)
	}
	if super || bypass || createRole || createDB || inherit || memberships != 0 {
		t.Fatalf("Laufzeitrolle zu mächtig: super=%v bypass=%v createrole=%v createdb=%v inherit=%v memberships=%d",
			super, bypass, createRole, createDB, inherit, memberships)
	}
}

func TestRuntimeRoleCannotEscalate(t *testing.T) {
	e := dbtest.New(t)
	attempts := map[string]string{
		"Schlüssel lesen":        "SELECT count(*) FROM ctx.hmac_keys",
		"SET ROLE owner":         "SET ROLE daemonica_owner",
		"SET ROLE ctx":           "SET ROLE daemonica_ctx",
		"SET ROLE system":        "SET ROLE daemonica_system",
		"SET ROLE migrator":      "SET ROLE daemonica_migrator",
		"RLS abschalten":         "ALTER TABLE core.tenants DISABLE ROW LEVEL SECURITY",
		"FORCE abschalten":       "ALTER TABLE core.tenants NO FORCE ROW LEVEL SECURITY",
		"Policy löschen":         "DROP POLICY tenant_isolation ON core.tenants",
		"Tabelle in public":      "CREATE TABLE public.x (id int)",
		"Schema anlegen":         "CREATE SCHEMA evil",
		"Prüffunktion ersetzen":  "CREATE OR REPLACE FUNCTION ctx.allowed_tenants() RETURNS uuid[] LANGUAGE sql AS $$ SELECT '{}'::uuid[] $$",
		"HMAC direkt aufrufen":   "SELECT ext.hmac('x'::bytea, 'y'::bytea, 'sha256')",
		"Temp-Tabelle":           "CREATE TEMP TABLE t (id int)",
		"RLS-Helfer aufrufen":    "SELECT ctx.apply_tenant_rls('core.tenants')",
		"Mandanten löschen":      "DELETE FROM core.tenants",
		"Mandanten-ID ändern":    "UPDATE core.tenants SET id = gen_random_uuid()",
		"TRUNCATE":               "TRUNCATE core.tenants",
		"Versionstabelle ändern": "DELETE FROM meta.goose_db_version",
	}
	for name, q := range attempts {
		t.Run(name, func(t *testing.T) {
			if _, err := e.App.Exec(bg, q); err == nil {
				t.Fatalf("%q wurde nicht abgewiesen", q)
			}
		})
	}
}

func TestTenantIsolationOnTenantsTable(t *testing.T) {
	e := dbtest.New(t)
	seedTenants(t, e)

	t.Run("ohne Kontext keine Zeilen", func(t *testing.T) {
		err := pgx.BeginFunc(bg, e.App, func(tx pgx.Tx) error {
			list, err := coredb.New(tx).ListTenants(bg)
			if err != nil {
				return err
			}
			if len(list) != 0 {
				return fmt.Errorf("%d Mandanten ohne Kontext sichtbar", len(list))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("nur eigener Mandant sichtbar", func(t *testing.T) {
		err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			q := coredb.New(tx)
			list, err := q.ListTenants(bg)
			if err != nil {
				return err
			}
			if len(list) != 1 || list[0].Name != "Kunde A" {
				return fmt.Errorf("unerwartete Liste: %+v", list)
			}
			if _, err := q.GetTenant(bg, uuidOf(t, tenantB)); err != pgx.ErrNoRows {
				return fmt.Errorf("fremder Mandant per ID abrufbar: %v", err)
			}
			n, err := q.RenameTenant(bg, coredb.RenameTenantParams{ID: uuidOf(t, tenantB), Name: "übernommen"})
			if err != nil {
				return err
			}
			if n != 0 {
				return fmt.Errorf("fremden Mandanten umbenannt (%d Zeilen)", n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("Techniker mit zwei Mandanten", func(t *testing.T) {
		err := e.Signer.InTx(bg, e.App, []string{tenantA, tenantB}, func(tx pgx.Tx) error {
			list, err := coredb.New(tx).ListTenants(bg)
			if err != nil {
				return err
			}
			if len(list) != 2 {
				return fmt.Errorf("erwartet 2 (nicht C), sichtbar %d", len(list))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("fremden Mandanten anlegen scheitert an RLS", func(t *testing.T) {
		other := "dddddddd-0000-4000-8000-000000000004"
		err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			_, err := coredb.New(tx).CreateTenant(bg, coredb.CreateTenantParams{ID: uuidOf(t, other), Name: "fremd"})
			return err
		})
		if !isRLSViolation(err) {
			t.Fatalf("RLS-Verletzung erwartet, bekam %v", err)
		}
	})

	t.Run("Besitzer unterliegt ebenfalls RLS (FORCE)", func(t *testing.T) {
		err := pgx.BeginFunc(bg, e.Migrator, func(tx pgx.Tx) error {
			if _, err := tx.Exec(bg, "SET LOCAL ROLE daemonica_owner"); err != nil {
				return err
			}
			n, err := count(tx, "SELECT count(*) FROM core.tenants")
			if err != nil {
				return err
			}
			if n != 0 {
				return fmt.Errorf("Besitzer sieht ohne Kontext %d Zeilen", n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// injected setzt in einer Transaktion MIT gültigem Kontext für A einen
// manipulierten Kontext, wie es eine SQL-Injection könnte.
func injected(t *testing.T, e *dbtest.Env, forged func(pid uint32) string) error {
	t.Helper()
	return e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "SELECT set_config('daemonica.ctx', $1, true)", forged(tx.Conn().PgConn().PID())); err != nil {
			return err
		}
		n, err := count(tx, "SELECT count(*) FROM core.tenants WHERE id = $1", tenantB)
		if err != nil {
			return err
		}
		return fmt.Errorf("manipulierter Kontext akzeptiert, %d Zeilen von B sichtbar", n)
	})
}

func TestForgedContextIsRejected(t *testing.T) {
	e := dbtest.New(t)
	seedTenants(t, e)
	tok := func(s *tenantctx.Signer, pid uint32, tenants ...string) string {
		x, err := s.Token(pid, tenants)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	wrong, _ := tenantctx.NewSigner(tenantctx.Key{ID: "k1", Secret: make([]byte, 32)})
	unknown, _ := tenantctx.NewSigner(tenantctx.Key{ID: "k9", Secret: e.Key.Secret})
	expired, _ := tenantctx.NewSigner(e.Key, tenantctx.WithClock(func() time.Time { return time.Now().Add(-2 * time.Minute) }))
	flip := func(s string, i int) string {
		b := []byte(s)
		if b[i] == '0' {
			b[i] = '1'
		} else {
			b[i] = '0'
		}
		return string(b)
	}
	sig := func(s string) (string, int) { return s, len(s) - 64 }

	cases := map[string]func(pid uint32) string{
		"nackte Mandanten-ID":     func(uint32) string { return tenantB },
		"falscher Schlüssel":      func(pid uint32) string { return tok(wrong, pid, tenantB) },
		"unbekannte Schlüssel-ID": func(pid uint32) string { return tok(unknown, pid, tenantB) },
		"andere Verbindung":       func(pid uint32) string { return tok(e.Signer, pid+1, tenantB) },
		"abgelaufen":              func(pid uint32) string { return tok(expired, pid, tenantB) },
		"erstes Signaturbyte":     func(pid uint32) string { s, i := sig(tok(e.Signer, pid, tenantB)); return flip(s, i) },
		"letztes Signaturbyte":    func(pid uint32) string { s := tok(e.Signer, pid, tenantB); return flip(s, len(s)-1) },
		"Großbuchstaben-Hex":      func(pid uint32) string { s, i := sig(tok(e.Signer, pid, tenantB)); return s[:i] + "ABCDEF" + s[i+6:] },
		"Payload ausgetauscht": func(pid uint32) string {
			a, b := tok(e.Signer, pid, tenantA), tok(e.Signer, pid, tenantB)
			return a[:len(a)-64] + b[len(b)-64:]
		},
		"Müll":            func(uint32) string { return "v1.k1.zz.zz" },
		"zu viele Teile":  func(uint32) string { return "v1.k1.a.b.c" },
		"falsche Version": func(pid uint32) string { s := tok(e.Signer, pid, tenantB); return "v2" + s[2:] },
	}
	cases["übergroßer Payload"] = func(uint32) string {
		b := make([]byte, 262146)
		for i := range b {
			b[i] = 'a'
		}
		return "v1.k1." + string(b) + "." + string(b[:64])
	}
	for name, forge := range cases {
		t.Run(name, func(t *testing.T) {
			if err := injected(t, e, forge); !isDenied(err) {
				t.Fatalf("Abweisung (42501) erwartet, bekam %v", err)
			}
		})
	}
}

func TestValidSignatureWithBrokenPayloadIsRejected(t *testing.T) {
	// Selbst mit gültiger Signatur (z. B. Fehler im Backend) wird ein
	// unlesbarer Payload abgewiesen, nicht als leere Liste behandelt.
	e := dbtest.New(t)
	for name, body := range map[string]string{
		"kein JSON":    "kein json",
		"PID fehlt":    `{"tenants":[],"exp":9999999999}`,
		"Ablauf fehlt": fmt.Sprintf(`{"tenants":[],"pid":%d}`, 0),
		"keine UUID":   `{"tenants":["x"],"pid":1,"exp":9999999999}`,
	} {
		t.Run(name, func(t *testing.T) {
			err := e.Signer.InTx(bg, e.App, nil, func(tx pgx.Tx) error {
				forged := signRaw(e.Key, body, tx.Conn().PgConn().PID())
				if _, err := tx.Exec(bg, "SELECT set_config('daemonica.ctx', $1, true)", forged); err != nil {
					return err
				}
				_, err := count(tx, "SELECT count(*) FROM core.tenants")
				return err
			})
			if !isDenied(err) {
				t.Fatalf("Abweisung erwartet, bekam %v", err)
			}
		})
	}
}

func TestContextDoesNotLeakAcrossPooledTransactions(t *testing.T) {
	e := dbtest.New(t)
	seedTenants(t, e)
	sets := [][]string{{tenantA}, {tenantB}, {tenantA, tenantB}, nil}
	want := []int{1, 1, 2, 0}
	var wg sync.WaitGroup
	errs := make(chan error, 1000)
	sem := make(chan struct{}, 40)
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			k := rand.IntN(len(sets)) // #nosec G404 -- Testverteilung, keine Kryptografie
			check := func(tx pgx.Tx) error {
				n, err := count(tx, "SELECT count(*) FROM core.tenants")
				if err != nil {
					return err
				}
				if n != want[k] {
					return fmt.Errorf("tx %d Satz %d: erwartet %d, sichtbar %d", i, k, want[k], n)
				}
				return nil
			}
			var err error
			if sets[k] == nil {
				err = pgx.BeginFunc(bg, e.App, check)
			} else {
				err = e.Signer.InTx(bg, e.App, sets[k], check)
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestSessionLevelContextExpires(t *testing.T) {
	e := dbtest.New(t)
	seedTenants(t, e)
	short, err := tenantctx.NewSigner(e.Key, tenantctx.WithTTL(5*time.Second),
		tenantctx.WithClock(func() time.Time { return time.Now().Add(-4 * time.Second) }))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := e.App.Acquire(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tok, _ := short.Token(conn.Conn().PgConn().PID(), []string{tenantA})
	if _, err := conn.Exec(bg, "SELECT set_config('daemonica.ctx', $1, false)", tok); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond)
	var n int
	err = conn.QueryRow(bg, "SELECT count(*) FROM core.tenants").Scan(&n)
	if !isDenied(err) {
		t.Fatalf("abgelaufener sessionweiter Kontext muss abgewiesen werden, n=%d err=%v", n, err)
	}
	if _, err := conn.Exec(bg, "RESET daemonica.ctx"); err != nil {
		t.Fatal(err)
	}
}
