package audit_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/audit"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
)

var bg = context.Background()

const (
	tenantA = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB = "bbbbbbbb-0000-4000-8000-000000000002"
)

func ev(tenant, action string) audit.Event {
	return audit.Event{
		TenantID: tenant, ActorType: audit.ActorUser, ActorID: "user-1", Action: action,
		TargetType: "tenant", TargetID: tenant, Outcome: audit.Success,
		RequestID: strings.Repeat("ab", 16), Details: map[string]any{"name": "neu", "n": 1.5},
	}
}

func setup(t *testing.T) *dbtest.Env {
	t.Helper()
	e := dbtest.New(t)
	e.CreateTenants(t, tenantA, tenantB)
	return e
}

func appendN(t *testing.T, e *dbtest.Env, tenant string, n int) {
	t.Helper()
	err := e.Signer.InTx(bg, e.App, []string{tenant}, func(tx pgx.Tx) error {
		for i := range n {
			if err := audit.Append(bg, tx, ev(tenant, fmt.Sprintf("tenant.action_%d", i))); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func verify(t *testing.T, e *dbtest.Env, tenant string) audit.Verification {
	t.Helper()
	var v audit.Verification
	err := e.Signer.InTx(bg, e.App, []string{tenant}, func(tx pgx.Tx) error {
		var err error
		v, err = audit.Verify(bg, tx, tenant)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestChainPerTenantIsContiguousAndVerifiable(t *testing.T) {
	e := setup(t)
	appendN(t, e, tenantA, 5)
	appendN(t, e, tenantB, 3)
	appendN(t, e, tenantA, 2)

	if v := verify(t, e, tenantA); !v.OK || v.Checked != 7 {
		t.Fatalf("A: %+v", v)
	}
	if v := verify(t, e, tenantB); !v.OK || v.Checked != 3 {
		t.Fatalf("B: %+v", v)
	}
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		recs, err := audit.List(bg, tx, tenantA, 0, 100)
		if err != nil {
			return err
		}
		for i, r := range recs {
			if r.Seq != int64(i+1) || r.ActorID != "user-1" || r.Outcome != audit.Success {
				return fmt.Errorf("Eintrag %d: %+v", i, r)
			}
		}
		if len(recs) != 7 {
			return fmt.Errorf("%d Einträge", len(recs))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentAppendsKeepChainIntact(t *testing.T) {
	e := setup(t)
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
				for range 5 {
					if err := audit.Append(bg, tx, ev(tenantA, "tenant.update")); err != nil {
						return err
					}
				}
				return nil
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if v := verify(t, e, tenantA); !v.OK || v.Checked != 100 {
		t.Fatalf("%+v", v)
	}
}

func TestRolledBackChangeLeavesNoEntry(t *testing.T) {
	e := setup(t)
	appendN(t, e, tenantA, 1)
	sentinel := errors.New("Fachfehler")
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		if err := audit.Append(bg, tx, ev(tenantA, "tenant.update")); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	appendN(t, e, tenantA, 1)
	if v := verify(t, e, tenantA); !v.OK || v.Checked != 2 {
		t.Fatalf("%+v", v)
	}
}

func TestAuditLogIsAppendOnly(t *testing.T) {
	e := setup(t)
	appendN(t, e, tenantA, 2)
	for _, role := range []struct {
		name string
		run  func(fn func(pgx.Tx) error) error
	}{
		{"daemonica_app", func(fn func(pgx.Tx) error) error { return e.Signer.InTx(bg, e.App, []string{tenantA}, fn) }},
		{"daemonica_worker", func(fn func(pgx.Tx) error) error { return e.Signer.InTx(bg, e.Worker, []string{tenantA}, fn) }},
		{"daemonica_owner", func(fn func(pgx.Tx) error) error {
			return e.Signer.InTx(bg, e.Migrator, []string{tenantA}, func(tx pgx.Tx) error {
				if _, err := tx.Exec(bg, "SET LOCAL ROLE daemonica_owner"); err != nil {
					return err
				}
				return fn(tx)
			})
		}},
	} {
		for _, q := range []string{
			"UPDATE audit.events SET outcome = 'failure' WHERE seq = 1",
			"DELETE FROM audit.events WHERE seq = 2",
			"TRUNCATE audit.events",
			"UPDATE audit.chain_heads SET last_seq = 0",
			"DELETE FROM audit.chain_heads",
		} {
			err := role.run(func(tx pgx.Tx) error { _, err := tx.Exec(bg, q); return err })
			if pgCode(err) != "42501" {
				t.Errorf("%s: %s: Zugriff verweigert erwartet, bekam %v", role.name, q, err)
			}
		}
	}
	// Laufzeitrollen dürfen Reihenfolge und Hashes gar nicht angeben.
	forged := "INSERT INTO audit.events (tenant_id, seq, actor_type, action, outcome, prev_hash, hash) VALUES ('" + tenantA + "', 99, 'system', 'x.y', 'success', '\\x00', '\\x00')"
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error { _, err := tx.Exec(bg, forged); return err })
	if pgCode(err) != "42501" {
		t.Errorf("App: Spaltenrechte erwartet, bekam %v", err)
	}
	// Selbst der Tabellenbesitzer kann sie nicht wirksam vorgeben: der Trigger überschreibt sie.
	err = e.Signer.InTx(bg, e.Migrator, []string{tenantA}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "SET LOCAL ROLE daemonica_owner"); err != nil {
			return err
		}
		_, err := tx.Exec(bg, forged)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if v := verify(t, e, tenantA); !v.OK || v.Checked != 3 {
		t.Fatalf("%+v", v)
	}
}

func TestTamperingIsDetected(t *testing.T) {
	cases := []struct {
		name, sql, reason string
		seq               int64
	}{
		{"Details geändert", "UPDATE audit.events SET details = '{\"name\":\"anders\"}' WHERE tenant_id = '" + tenantA + "' AND seq = 2", "hash", 2},
		{"Ergebnis geändert und Hash neu berechnet", "UPDATE audit.events SET outcome = 'denied' WHERE tenant_id = '" + tenantA + "' AND seq = 3; " +
			"UPDATE audit.events e SET hash = sha256(e.prev_hash || audit.canonical(e)) WHERE tenant_id = '" + tenantA + "' AND seq = 3", "prev_hash", 4},
		{"Eintrag in der Mitte gelöscht", "DELETE FROM audit.events WHERE tenant_id = '" + tenantA + "' AND seq = 2", "gap", 2},
		{"letzter Eintrag gelöscht", "DELETE FROM audit.events WHERE tenant_id = '" + tenantA + "' AND seq = 4", "head", 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			appendN(t, e, tenantA, 4)
			appendN(t, e, tenantB, 2)
			// Angreifer mit Superuser-Rechten umgeht Trigger und RLS.
			tx, err := e.Super.Begin(bg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(bg) }()
			for _, q := range []string{"ALTER TABLE audit.events DISABLE TRIGGER USER"} {
				if _, err := tx.Exec(bg, q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := tx.Exec(bg, c.sql); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(bg, "ALTER TABLE audit.events ENABLE TRIGGER USER"); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(bg); err != nil {
				t.Fatal(err)
			}
			v := verify(t, e, tenantA)
			if v.OK || v.Reason != c.reason || v.FirstBadSeq != c.seq {
				t.Fatalf("erwartet %s bei %d, bekam %+v", c.reason, c.seq, v)
			}
			if v := verify(t, e, tenantB); !v.OK {
				t.Fatalf("Kette B betroffen: %+v", v)
			}
		})
	}
}

func TestAuditIsTenantIsolated(t *testing.T) {
	e := setup(t)
	appendN(t, e, tenantB, 2)
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		return audit.Append(bg, tx, ev(tenantB, "tenant.update"))
	})
	if pgCode(err) != "42501" {
		t.Fatalf("Schreiben für fremden Mandanten: RLS-Verletzung erwartet, bekam %v", err)
	}
	err = e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		recs, err := audit.List(bg, tx, tenantB, 0, 100)
		if err != nil {
			return err
		}
		var heads int
		if err := tx.QueryRow(bg, "SELECT count(*) FROM audit.chain_heads").Scan(&heads); err != nil {
			return err
		}
		if len(recs) != 0 || heads != 0 {
			return fmt.Errorf("fremde Einträge sichtbar: %d, Köpfe %d", len(recs), heads)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEventValidation(t *testing.T) {
	ok := ev(tenantA, "tenant.update")
	mut := func(f func(*audit.Event)) audit.Event { x := ok; f(&x); return x }
	cases := map[string]audit.Event{
		"Aktion ohne Modul":      mut(func(e *audit.Event) { e.Action = "update" }),
		"Aktion mit Großbuchst.": mut(func(e *audit.Event) { e.Action = "Tenant.Update" }),
		"unbekannter Akteur":     mut(func(e *audit.Event) { e.ActorType = "admin" }),
		"Benutzer ohne ID":       mut(func(e *audit.Event) { e.ActorID = "" }),
		"unbekanntes Ergebnis":   mut(func(e *audit.Event) { e.Outcome = "ok" }),
		"Request-ID vom Client":  mut(func(e *audit.Event) { e.RequestID = "client-wert" }),
		"Passwort in Details":    mut(func(e *audit.Event) { e.Details = map[string]any{"new_password": "x"} }),
		"Token verschachtelt":    mut(func(e *audit.Event) { e.Details = map[string]any{"a": []any{map[string]any{"api_key": "x"}}} }),
		"Details zu groß":        mut(func(e *audit.Event) { e.Details = map[string]any{"x": strings.Repeat("a", audit.MaxDetailsBytes)} }),
	}
	for name, x := range cases {
		t.Run(name, func(t *testing.T) {
			// Validierung greift vor jedem Datenbankzugriff: tx darf nil sein.
			if err := audit.Append(bg, nil, x); !errors.Is(err, audit.ErrInvalid) {
				t.Fatalf("ErrInvalid erwartet, bekam %v", err)
			}
		})
	}
}
