// Package dbtest stellt für Integrationstests eine frische, migrierte
// Wegwerf-Datenbank bereit.
//
// Benötigt eine PostgreSQL-Instanz NUR für Tests und deren Superuser-URL in
// DAEMONICA_TEST_PG_URL (z. B. postgres://postgres:pw@127.0.0.1:55432/postgres).
// Ist die Variable nicht gesetzt, werden die Tests übersprungen, außer
// DAEMONICA_TEST_REQUIRE_DB=1 ist gesetzt (CI): dann schlagen sie fehl.
package dbtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbadmin"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

// Env ist eine frisch angelegte Testdatenbank.
type Env struct {
	Name        string
	SuperURL    string // Superuser, Zieldatenbank (umgeht RLS; nur für Prüfungen)
	MigratorURL string
	AppURL      string
	WorkerURL   string
	Super       *pgxpool.Pool
	Migrator    *pgxpool.Pool
	App         *pgxpool.Pool
	Worker      *pgxpool.Pool
	Key         tenantctx.Key
	Signer      *tenantctx.Signer
}

// RequireDB liefert die Superuser-URL oder überspringt bzw. scheitert.
func RequireDB(tb testing.TB) string {
	tb.Helper()
	u := os.Getenv("DAEMONICA_TEST_PG_URL")
	if u == "" {
		if os.Getenv("DAEMONICA_TEST_REQUIRE_DB") == "1" {
			tb.Fatal("DAEMONICA_TEST_PG_URL fehlt, aber DAEMONICA_TEST_REQUIRE_DB=1")
		}
		tb.Skip("DAEMONICA_TEST_PG_URL nicht gesetzt; Datenbanktests übersprungen")
	}
	return u
}

// rolePassword leitet ein Testpasswort aus der Superuser-URL ab. Rollen sind
// clusterweit; parallele Testpakete müssen dasselbe Passwort setzen. Das
// Passwort wird nirgends gespeichert und gilt nur für die Testinstanz.
func rolePassword(superURL, role string) string {
	h := sha256.Sum256([]byte("daemonica-test\x00" + superURL + "\x00" + role))
	return hex.EncodeToString(h[:])
}

// roleLockKey: Advisory Lock (in der Admin-Datenbank) für clusterweite
// Rollenänderungen paralleler Testpakete.
const roleLockKey = 7464501

// LockRoles serialisiert Tests, die clusterweite Rollen ändern (ALTER ROLE,
// GRANT rolle TO rolle), mit dem Bootstrap paralleler Testpakete. Sonst
// meldet PostgreSQL "tuple concurrently updated". Aufruf: defer
// dbtest.LockRoles(t)().
func LockRoles(tb testing.TB) func() {
	tb.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, RequireDB(tb))
	if err != nil {
		tb.Fatalf("Verbindung zur Test-Instanz: %v", err)
	}
	if _, err := c.Exec(ctx, "SELECT pg_advisory_lock($1)", roleLockKey); err != nil {
		_ = c.Close(ctx)
		tb.Fatal(err)
	}
	return func() { _ = c.Close(ctx) }
}

// New legt eine frische Datenbank an, führt Bootstrap und alle Migrationen
// aus und hinterlegt einen HMAC-Schlüssel. Aufräumen über tb.Cleanup.
func New(tb testing.TB) *Env {
	tb.Helper()
	return NewAt(tb, 0)
}

// NewAt wie New, migriert aber nur bis version (0 = alle) und legt bei
// version > 0 keinen Schlüssel an.
func NewAt(tb testing.TB, version int64) *Env {
	tb.Helper()
	ctx := context.Background()
	admin := RequireDB(tb)

	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		tb.Fatal(err)
	}
	e := &Env{Name: "daemonica_test_" + hex.EncodeToString(b)}

	root, err := pgx.Connect(ctx, admin)
	if err != nil {
		tb.Fatalf("Verbindung zur Test-Instanz: %v", err)
	}
	if _, err := root.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{e.Name}.Sanitize()); err != nil {
		tb.Fatal(err)
	}
	// Rollen sind clusterweit. Testpakete laufen parallel; gleichzeitige
	// ALTER ROLE/GRANT führen sonst zu "tuple concurrently updated".
	// Die Sperre gilt bis zum Schließen von root nach dem Bootstrap.
	if _, err := root.Exec(ctx, "SELECT pg_advisory_lock($1)", roleLockKey); err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = root.Close(ctx) }()
	tb.Cleanup(func() {
		e.closePools()
		c, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{e.Name}.Sanitize()+" WITH (FORCE)")
	})

	u, err := url.Parse(admin)
	if err != nil {
		tb.Fatal(err)
	}
	u.Path = "/" + e.Name
	e.SuperURL = u.String()
	roleURL := func(role string) string {
		r := *u
		r.User = url.UserPassword(role, rolePassword(admin, role))
		return r.String()
	}
	e.MigratorURL, e.AppURL, e.WorkerURL = roleURL(dbadmin.RoleMigrator), roleURL(dbadmin.RoleApp), roleURL(dbadmin.RoleWorker)

	su, err := pgx.Connect(ctx, e.SuperURL)
	if err != nil {
		tb.Fatal(err)
	}
	if err := dbadmin.Bootstrap(ctx, su); err != nil {
		tb.Fatal(err)
	}
	for _, role := range []string{dbadmin.RoleMigrator, dbadmin.RoleApp, dbadmin.RoleWorker} {
		if err := dbadmin.SetPassword(ctx, su, role, rolePassword(admin, role)); err != nil {
			tb.Fatal(err)
		}
	}
	_ = su.Close(ctx)
	_ = root.Close(ctx) // gibt die Bootstrap-Sperre frei

	if err := dbadmin.MigrateTo(ctx, e.MigratorURL, version, nil); err != nil {
		tb.Fatal(err)
	}

	e.Super = mustPool(tb, e.SuperURL, 4)
	e.Migrator = mustPool(tb, e.MigratorURL, 4)
	e.App = mustPool(tb, e.AppURL, 10)
	e.Worker = mustPool(tb, e.WorkerURL, 12)

	if version == 0 {
		e.Key, err = tenantctx.GenerateKey("k1")
		if err != nil {
			tb.Fatal(err)
		}
		e.AddKey(tb, e.Key)
		e.Signer, err = tenantctx.NewSigner(e.Key)
		if err != nil {
			tb.Fatal(err)
		}
	}
	return e
}

// AddKey hinterlegt einen weiteren HMAC-Schlüssel in der Datenbank.
func (e *Env) AddKey(tb testing.TB, k tenantctx.Key) {
	tb.Helper()
	ctx := context.Background()
	c, err := e.Migrator.Acquire(ctx)
	if err != nil {
		tb.Fatal(err)
	}
	defer c.Release()
	if err := dbadmin.AddKey(ctx, c.Conn(), k); err != nil {
		tb.Fatal(err)
	}
}

func (e *Env) closePools() {
	for _, p := range []*pgxpool.Pool{e.App, e.Worker, e.Migrator, e.Super} {
		if p != nil {
			p.Close()
		}
	}
}

func mustPool(tb testing.TB, connString string, size int) *pgxpool.Pool {
	tb.Helper()
	cfg, err := pgxpool.ParseConfig(connString)
	if err != nil {
		tb.Fatal(err)
	}
	cfg.MaxConns = int32(size) // #nosec G115 -- kleine Konstante
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		tb.Fatal(fmt.Errorf("pool: %w", err))
	}
	return p
}

// CreateTenants legt Mandanten mit den angegebenen IDs an, jeden in seinem
// eigenen signierten Kontext.
func (e *Env) CreateTenants(tb testing.TB, ids ...string) {
	tb.Helper()
	for _, id := range ids {
		err := e.Signer.InTx(context.Background(), e.App, []string{id}, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), "INSERT INTO core.tenants (id, name) VALUES ($1, $2)", id, "Mandant "+id[:8])
			return err
		})
		if err != nil {
			tb.Fatalf("Mandant %s anlegen: %v", id, err)
		}
	}
}
