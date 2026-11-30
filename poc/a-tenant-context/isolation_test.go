package poc

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
)

var bg = context.Background()

// v2 führt fn als Laufzeitrolle mit signiertem Kontext für tenants aus.
func v2(t *testing.T, tenants []string, fn func(pgx.Tx) error) error {
	t.Helper()
	return signer.InTx(bg, appPool, tenants, fn)
}

func count(tx pgx.Tx, q string, args ...any) (int, error) {
	var n int
	err := tx.QueryRow(bg, q, args...).Scan(&n)
	return n, err
}

// isDenied: von ctx.allowed_tenants() abgewiesener Kontext.
func isDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501" && // insufficient_privilege
		strings.Contains(pgErr.Message, "tenant context rejected")
}

func isRLSViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501" &&
		strings.Contains(pgErr.Message, "row-level security")
}

func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// ---------------------------------------------------------------------------
// Rollen und Rechte
// ---------------------------------------------------------------------------

func TestRuntimeRoleHasNoBypass(t *testing.T) {
	var super, bypass, createRole, createDB bool
	err := appPool.QueryRow(bg, `SELECT rolsuper, rolbypassrls, rolcreaterole, rolcreatedb
		FROM pg_roles WHERE rolname = current_user`).Scan(&super, &bypass, &createRole, &createDB)
	if err != nil {
		t.Fatal(err)
	}
	if super || bypass || createRole || createDB {
		t.Fatalf("runtime role too powerful: super=%v bypassrls=%v createrole=%v createdb=%v", super, bypass, createRole, createDB)
	}
	var memberships int
	if err := appPool.QueryRow(bg, `SELECT count(*) FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member WHERE r.rolname = current_user`).Scan(&memberships); err != nil {
		t.Fatal(err)
	}
	if memberships != 0 {
		t.Fatalf("runtime role must not be member of other roles, has %d", memberships)
	}
}

func TestRuntimeRoleCannotEscalate(t *testing.T) {
	attempts := map[string]string{
		"read key table":    "SELECT count(*) FROM ctx.hmac_keys",
		"set role owner":    "SET ROLE daemonica_owner",
		"set role ctx":      "SET ROLE daemonica_ctx",
		"disable rls":       "ALTER TABLE v2.devices DISABLE ROW LEVEL SECURITY",
		"no force rls":      "ALTER TABLE v2.devices NO FORCE ROW LEVEL SECURITY",
		"drop policy":       "DROP POLICY tenant_isolation ON v2.devices",
		"create in public":  "CREATE TABLE public.x (id int)",
		"create schema":     "CREATE SCHEMA evil",
		"replace ctx func":  "CREATE OR REPLACE FUNCTION ctx.allowed_tenants() RETURNS uuid[] LANGUAGE sql AS $$ SELECT '{}'::uuid[] $$",
		"call hmac":         "SELECT ext.hmac('x', 'y', 'sha256')",
		"create temp table": "CREATE TEMP TABLE t (id int)",
	}
	for name, q := range attempts {
		t.Run(name, func(t *testing.T) {
			_, err := appPool.Exec(bg, q)
			if err == nil {
				t.Fatalf("expected %q to be rejected", q)
			}
			t.Logf("abgewiesen: %v", err)
		})
	}
}

// ---------------------------------------------------------------------------
// Variante 2 (signierter Kontext): Isolation
// ---------------------------------------------------------------------------

func TestV2NoContextSeesNothing(t *testing.T) {
	err := pgx.BeginFunc(bg, appPool, func(tx pgx.Tx) error {
		for _, tbl := range []string{"v2.tenants", "v2.devices", "v2.jobs", "v2.device_jobs"} {
			n, err := count(tx, "SELECT count(*) FROM "+tbl)
			if err != nil {
				return err
			}
			if n != 0 {
				return fmt.Errorf("%s: expected 0 rows without context, got %d", tbl, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(bg, appPool, func(tx pgx.Tx) error {
		_, err := tx.Exec(bg, "INSERT INTO v2.devices (tenant_id, hostname) VALUES ($1, 'x')", tenantA)
		return err
	})
	if !isRLSViolation(err) {
		t.Fatalf("insert without context: expected RLS violation, got %v", err)
	}
}

func TestV2SeesOnlyOwnTenant(t *testing.T) {
	err := v2(t, []string{tenantA}, func(tx pgx.Tx) error {
		checks := map[string]int{
			"SELECT count(*) FROM v2.tenants":                                        1,
			"SELECT count(*) FROM v2.devices":                                        1,
			"SELECT count(*) FROM v2.jobs":                                           1,
			"SELECT count(*) FROM v2.device_jobs":                                    1,
			"SELECT count(*) FROM v2.devices WHERE tenant_id = '" + tenantB + "'":    0,
			"SELECT count(*) FROM v2.devices d JOIN v2.jobs j ON j.device_id = d.id": 1,
			// Join absichtlich OHNE tenant_id-Bedingung: RLS filtert trotzdem beide Seiten.
			"SELECT count(*) FROM v2.jobs j CROSS JOIN v2.devices d": 1,
		}
		for q, want := range checks {
			got, err := count(tx, q)
			if err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
			if got != want {
				return fmt.Errorf("%s: want %d, got %d", q, want, got)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestV2CrossTenantWritesFail(t *testing.T) {
	err := v2(t, []string{tenantA}, func(tx pgx.Tx) error {
		// UPDATE/DELETE auf fremde Zeilen: 0 betroffene Zeilen.
		for _, q := range []string{
			"UPDATE v2.devices SET hostname = 'pwned' WHERE id = '" + deviceB + "'",
			"DELETE FROM v2.jobs WHERE tenant_id = '" + tenantB + "'",
			"UPDATE v2.devices SET hostname = 'pwned' WHERE tenant_id = '" + tenantB + "'",
		} {
			tag, err := tx.Exec(bg, q)
			if err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
			if tag.RowsAffected() != 0 {
				return fmt.Errorf("%s: affected %d foreign rows", q, tag.RowsAffected())
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]string{
		"insert foreign tenant":     "INSERT INTO v2.devices (tenant_id, hostname) VALUES ('" + tenantB + "', 'x')",
		"move own row to foreign":   "UPDATE v2.devices SET tenant_id = '" + tenantB + "' WHERE id = '" + deviceA + "'",
		"insert job foreign tenant": "INSERT INTO v2.jobs (tenant_id, device_id, action) VALUES ('" + tenantB + "', '" + deviceB + "', 'x')",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			err := v2(t, []string{tenantA}, func(tx pgx.Tx) error {
				_, err := tx.Exec(bg, q)
				return err
			})
			if !isRLSViolation(err) && !isFKViolation(err) {
				t.Fatalf("expected RLS/FK violation, got %v", err)
			}
		})
	}
}

func TestV2CompositeFKBlocksCrossTenantReference(t *testing.T) {
	// Job in Mandant A, der auf das Gerät von Mandant B zeigt. RLS greift bei FK-Prüfungen
	// NICHT (PostgreSQL prüft FKs ohne RLS); deshalb ist der Composite FK nötig.
	err := v2(t, []string{tenantA}, func(tx pgx.Tx) error {
		_, err := tx.Exec(bg, "INSERT INTO v2.jobs (tenant_id, device_id, action) VALUES ($1, $2, 'x')", tenantA, deviceB)
		return err
	})
	if !isFKViolation(err) {
		t.Fatalf("expected FK violation, got %v", err)
	}
}

func TestV2MultiTenantTechnician(t *testing.T) {
	err := v2(t, []string{tenantA, tenantB}, func(tx pgx.Tx) error {
		n, err := count(tx, "SELECT count(*) FROM v2.devices")
		if err != nil {
			return err
		}
		if n != 2 {
			return fmt.Errorf("want 2 devices for A+B, got %d", n)
		}
		n, err = count(tx, "SELECT count(*) FROM v2.tenants")
		if err != nil {
			return err
		}
		if n != 2 {
			return fmt.Errorf("want 2 tenants (not C), got %d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestV2OwnerIsAlsoSubjectToRLS(t *testing.T) {
	// FORCE ROW LEVEL SECURITY: auch der Tabellenbesitzer (Migrator) sieht ohne Kontext nichts.
	err := pgx.BeginFunc(bg, migPool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "SET LOCAL ROLE daemonica_owner"); err != nil {
			return err
		}
		n, err := count(tx, "SELECT count(*) FROM v2.devices")
		if err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("owner without context sees %d rows", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// Variante 2: Angriffe auf den Kontext (simulierte SQL-Injection)
// ---------------------------------------------------------------------------

// injected setzt innerhalb einer Transaktion MIT gültigem Kontext für A einen
// manipulierten Kontext, wie es eine SQL-Injection könnte, und liest dann Geräte.
func injected(t *testing.T, forged func(pid uint32) string) error {
	t.Helper()
	return v2(t, []string{tenantA}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "SELECT set_config('daemonica.ctx', $1, true)", forged(tx.Conn().PgConn().PID())); err != nil {
			return err
		}
		var n int
		err := tx.QueryRow(bg, "SELECT count(*) FROM v2.devices WHERE tenant_id = $1", tenantB).Scan(&n)
		if err != nil {
			return err
		}
		return fmt.Errorf("forged context accepted, saw %d rows of tenant B", n)
	})
}

func TestV2ForgedContextIsRejected(t *testing.T) {
	wrongKey := tenantctx.Signer{KeyID: "k1", Key: []byte(strings.Repeat("x", 32)), TTL: time.Minute}
	otherPID := func(pid uint32) string { tok, _ := signer.Token(pid+1, []string{tenantB}); return tok }
	expired := tenantctx.Signer{KeyID: "k1", Key: signer.Key, TTL: time.Minute, Now: func() time.Time { return time.Now().Add(-2 * time.Minute) }}

	cases := map[string]func(pid uint32) string{
		"plain tenant id": func(uint32) string { return tenantB },
		"wrong key":       func(pid uint32) string { tok, _ := wrongKey.Token(pid, []string{tenantB}); return tok },
		"unknown key id": func(pid uint32) string {
			tok, _ := tenantctx.Signer{KeyID: "k9", Key: signer.Key}.Token(pid, []string{tenantB})
			return tok
		},
		"other connection": otherPID,
		"expired":          func(pid uint32) string { tok, _ := expired.Token(pid, []string{tenantB}); return tok },
		"tampered tenants": func(pid uint32) string {
			tok, _ := signer.Token(pid, []string{tenantA})
			parts := strings.Split(tok, ".")
			parts[2] = strings.Replace(parts[2], fmt.Sprintf("%x", tenantA), fmt.Sprintf("%x", tenantB), 1)
			return strings.Join(parts, ".")
		},
		"garbage":        func(uint32) string { return "v1.k1.zz.zz" },
		"too many parts": func(uint32) string { return "v1.k1.a.b.c" },
	}
	for name, forge := range cases {
		t.Run(name, func(t *testing.T) {
			err := injected(t, forge)
			if !isDenied(err) {
				t.Fatalf("expected rejection (42501), got %v", err)
			}
			t.Logf("abgewiesen: %v", err)
		})
	}
}

func TestV2ContextDoesNotLeakAcrossPooledTransactions(t *testing.T) {
	// 1.000 Transaktionen, 50 parallel, über nur 10 Pool-Verbindungen, abwechselnd A, B, A+B
	// und ganz ohne Kontext. Jede prüft, dass sie genau ihre Zeilen sieht.
	tenantSets := [][]string{{tenantA}, {tenantB}, {tenantA, tenantB}, nil}
	want := []int{1, 1, 2, 0}
	var wg sync.WaitGroup
	errs := make(chan error, 1000)
	sem := make(chan struct{}, 50)
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			k := rand.IntN(len(tenantSets))
			check := func(tx pgx.Tx) error {
				n, err := count(tx, "SELECT count(*) FROM v2.devices")
				if err != nil {
					return err
				}
				if n != want[k] {
					return fmt.Errorf("tx %d set %d: want %d got %d", i, k, want[k], n)
				}
				return nil
			}
			var err error
			if tenantSets[k] == nil {
				err = pgx.BeginFunc(bg, appPool, check)
			} else {
				err = signer.InTx(bg, appPool, tenantSets[k], check)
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

func TestV2SessionLevelSetDoesNotSurviveIntoNextTx(t *testing.T) {
	// Falls Code (oder eine Injection) den Kontext versehentlich sessionweit statt
	// transaktionslokal setzt, darf er trotzdem nur so lange gelten, wie er gültig signiert ist.
	// Hier: sessionweit gesetzter Kontext auf einer Verbindung, die danach in den Pool zurückgeht.
	conn, err := appPool.Acquire(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tok, _ := tenantctx.Signer{KeyID: "k1", Key: signer.Key, TTL: time.Second}.Token(conn.Conn().PgConn().PID(), []string{tenantA})
	if _, err := conn.Exec(bg, "SELECT set_config('daemonica.ctx', $1, false)", tok); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond)
	var n int
	err = conn.QueryRow(bg, "SELECT count(*) FROM v2.devices").Scan(&n)
	if !isDenied(err) {
		t.Fatalf("expired session-level context must be rejected, got n=%d err=%v", n, err)
	}
	// Aufräumen, damit die Verbindung sauber in den Pool zurückgeht.
	if _, err := conn.Exec(bg, "RESET daemonica.ctx"); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// Variante 1 (naive Sessionvariable): dokumentiert die Schwachstelle
// ---------------------------------------------------------------------------

func TestV1IsolationWorksForHonestCode(t *testing.T) {
	err := tenantctx.NaiveInTx(bg, appPool, tenantA, func(tx pgx.Tx) error {
		n, err := count(tx, "SELECT count(*) FROM v1.devices")
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("want 1, got %d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestV1IsBypassedBySQLInjection(t *testing.T) {
	// ERWARTETE SCHWACHSTELLE: Wer SQL ausführen kann, setzt einfach eine fremde Tenant-ID.
	// Dieser Test ist grün, solange die Schwachstelle von Variante 1 nachweisbar ist.
	var seen int
	err := tenantctx.NaiveInTx(bg, appPool, tenantA, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "SELECT set_config('daemonica.tenant_id', $1, true)", tenantB); err != nil {
			return err
		}
		var err error
		seen, err = count(tx, "SELECT count(*) FROM v1.devices WHERE tenant_id = $1", tenantB)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Fatalf("expected the naive variant to be bypassable (saw %d rows of B)", seen)
	}
	t.Logf("BESTÄTIGT: Variante 1 gibt nach set_config-Injection %d Zeile(n) von Mandant B preis", seen)
}
