package dbtests

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Cross-Tenant-Negativtests auf einer Beispielstruktur mit Composite FK und
// Partitionen (CLAUDE.md Abschnitt 3; Auflage ADR-0022 „partitionierte Tabellen“).
func TestCrossTenantOnFixture(t *testing.T) {
	e, f := withFixture(t)

	t.Run("SELECT und JOIN sehen nur eigene Zeilen", func(t *testing.T) {
		err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			checks := map[string]int{
				"SELECT count(*) FROM fx.devices":                                    1,
				"SELECT count(*) FROM fx.events":                                     2,
				"SELECT count(*) FROM fx.events WHERE tenant_id = '" + tenantB + "'": 0,
				// Join absichtlich ohne tenant_id-Bedingung.
				"SELECT count(*) FROM fx.events ev CROSS JOIN fx.devices d": 2,
			}
			for q, want := range checks {
				got, err := count(tx, q)
				if err != nil {
					return fmt.Errorf("%s: %w", q, err)
				}
				if got != want {
					return fmt.Errorf("%s: erwartet %d, bekam %d", q, want, got)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("UPDATE und DELETE auf fremde Zeilen treffen nichts", func(t *testing.T) {
		err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			for _, q := range []string{
				"UPDATE fx.devices SET hostname = 'x' WHERE id = '" + f.devB + "'",
				"DELETE FROM fx.devices WHERE tenant_id = '" + tenantB + "'",
				"UPDATE fx.events SET expires_at = now() WHERE tenant_id = '" + tenantB + "'",
				"DELETE FROM fx.events WHERE tenant_id = '" + tenantB + "'",
			} {
				tag, err := tx.Exec(bg, q)
				if err != nil {
					return fmt.Errorf("%s: %w", q, err)
				}
				if tag.RowsAffected() != 0 {
					return fmt.Errorf("%s: %d fremde Zeilen betroffen", q, tag.RowsAffected())
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	cases := map[string]string{
		"fremden Mandanten einfügen":                         "INSERT INTO fx.devices (tenant_id, hostname) VALUES ('" + tenantB + "', 'x')",
		"eigene Zeile zu fremdem schieben":                   "UPDATE fx.devices SET tenant_id = '" + tenantB + "' WHERE id = '" + f.devA + "'",
		"Ereignis bei fremdem Mandanten":                     "INSERT INTO fx.events (tenant_id, device_id, at, expires_at) VALUES ('" + tenantB + "', '" + f.devB + "', '2026-02-01', now())",
		"Ereignis in andere Partition und fremden Mandanten": "UPDATE fx.events SET tenant_id = '" + tenantB + "', at = '2027-02-01' WHERE tenant_id = '" + tenantA + "'",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
				_, err := tx.Exec(bg, q)
				return err
			})
			if !isRLSViolation(err) && !isFKViolation(err) {
				t.Fatalf("RLS- oder FK-Verletzung erwartet, bekam %v", err)
			}
		})
	}

	t.Run("Composite FK verhindert Verweis auf fremdes Gerät", func(t *testing.T) {
		// FK-Prüfungen laufen in PostgreSQL ohne RLS; nur der Composite FK schützt.
		err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			_, err := tx.Exec(bg, "INSERT INTO fx.events (tenant_id, device_id, at, expires_at) VALUES ($1, $2, '2026-03-01', now())", tenantA, f.devB)
			return err
		})
		if !isFKViolation(err) {
			t.Fatalf("FK-Verletzung erwartet, bekam %v", err)
		}
	})

	t.Run("kein direkter Zugriff auf Partitionen", func(t *testing.T) {
		for _, q := range []string{
			"SELECT count(*) FROM fx.events_2026",
			"DELETE FROM fx.events_2027",
			"INSERT INTO fx.events_2026 (tenant_id, device_id, at, expires_at) VALUES ('" + tenantB + "', '" + f.devB + "', '2026-01-02', now())",
		} {
			err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
				_, err := tx.Exec(bg, q)
				return err
			})
			if !isPermissionDenied(err) {
				t.Fatalf("%s: Zugriff verweigert erwartet, bekam %v", q, err)
			}
		}
	})

	t.Run("Partitionen haben eigene RLS (Schutz auch bei späteren Grants)", func(t *testing.T) {
		var n int
		err := e.Migrator.QueryRow(bg, `SELECT count(*) FROM pg_class
			WHERE relname IN ('events_2026','events_2027') AND relrowsecurity AND relforcerowsecurity`).Scan(&n)
		if err != nil || n != 2 {
			t.Fatalf("Partitionen ohne RLS: n=%d err=%v", n, err)
		}
	})
}

// Auflage ADR-0022 „Systemjobs ohne Mandantenbezug“: eng begrenzte
// SECURITY-DEFINER-Funktion der Rolle daemonica_system statt BYPASSRLS.
func TestSystemJobPattern(t *testing.T) {
	e, _ := withFixture(t)

	var purged int64
	if err := e.App.QueryRow(bg, "SELECT sys.fx_purge_expired_events()").Scan(&purged); err != nil {
		t.Fatal(err)
	}
	if purged != 2 {
		t.Fatalf("erwartet 2 abgelaufene Ereignisse (A und B), gelöscht %d", purged)
	}
	// Gültige Ereignisse beider Mandanten sind noch da (Superuser-Sicht).
	var left int
	if err := e.Super.QueryRow(bg, "SELECT count(*) FROM fx.events").Scan(&left); err != nil || left != 2 {
		t.Fatalf("erwartet 2 verbleibende Ereignisse, n=%d err=%v", left, err)
	}
	// Die Funktion öffnet keinen Lesezugang: ohne Kontext sieht die App weiterhin nichts.
	err := pgx.BeginFunc(bg, e.App, func(tx pgx.Tx) error {
		n, err := count(tx, "SELECT count(*) FROM fx.events")
		if err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("App sieht ohne Kontext %d Ereignisse", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Die App kann die Systemrolle nicht annehmen.
	if _, err := e.App.Exec(bg, "SET ROLE daemonica_system"); err == nil {
		t.Fatal("App konnte daemonica_system annehmen")
	}
}
