// Integrationstests der Mandantentrennung (ADR-0022, Phase 1 / M2).
// Laufen gegen eine Wegwerf-PostgreSQL-Instanz (siehe dbtest).
package dbtests

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
)

var bg = context.Background()

const (
	tenantA = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB = "bbbbbbbb-0000-4000-8000-000000000002"
	tenantC = "cccccccc-0000-4000-8000-000000000003"
)

func uuidOf(t testing.TB, s string) pgtype.UUID {
	t.Helper()
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		t.Fatal(err)
	}
	return u
}

// isDenied: von ctx.allowed_tenants() abgewiesener Kontext.
func isDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501" && strings.Contains(pgErr.Message, "tenant context rejected")
}

func isRLSViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501" && strings.Contains(pgErr.Message, "row-level security")
}

func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func isPermissionDenied(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
}

// seedTenants legt Mandanten A, B und C an, jeden in seinem eigenen Kontext.
func seedTenants(t *testing.T, e *dbtest.Env) {
	t.Helper()
	for _, x := range []struct{ id, name string }{{tenantA, "Kunde A"}, {tenantB, "Kunde B"}, {tenantC, "Kunde C"}} {
		err := e.Signer.InTx(bg, e.App, []string{x.id}, func(tx pgx.Tx) error {
			_, err := coredb.New(tx).CreateTenant(bg, coredb.CreateTenantParams{ID: uuidOf(t, x.id), Name: x.name})
			return err
		})
		if err != nil {
			t.Fatalf("Mandant %s anlegen: %v", x.name, err)
		}
	}
}

// asOwner führt fn als Migrator mit SET LOCAL ROLE daemonica_owner aus und
// rollt danach immer zurück (für Fixture-DDL in Negativtests).
func asOwnerRollback(t *testing.T, e *dbtest.Env, fn func(pgx.Tx) error) {
	t.Helper()
	tx, err := e.Migrator.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(bg) }()
	if _, err := tx.Exec(bg, "SET LOCAL ROLE daemonica_owner"); err != nil {
		t.Fatal(err)
	}
	if err := fn(tx); err != nil {
		t.Fatal(err)
	}
}

// execAsMigrator führt mehrere Anweisungen als Migrator aus (bleibt bestehen).
func execAsMigrator(t *testing.T, e *dbtest.Env, sql string) {
	t.Helper()
	c, err := e.Migrator.Acquire(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	if _, err := c.Conn().PgConn().Exec(bg, sql).ReadAll(); err != nil {
		t.Fatalf("Fixture: %v", err)
	}
}

func count(tx pgx.Tx, q string, args ...any) (int, error) {
	var n int
	err := tx.QueryRow(bg, q, args...).Scan(&n)
	return n, err
}
