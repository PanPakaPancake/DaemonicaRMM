package poc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
)

var (
	appPool    *pgxpool.Pool // daemonica_app
	workerPool *pgxpool.Pool // daemonica_worker
	suPool     *pgxpool.Pool // Superuser: nur Seed und Prüfungen
	signer     tenantctx.Signer
	tenantA    = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB    = "bbbbbbbb-0000-4000-8000-000000000002"
	deviceA    = "aaaaaaaa-1111-4000-8000-000000000001"
	deviceB    = "bbbbbbbb-1111-4000-8000-000000000002"
	testDB     = "poc_job_queue"
)

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func TestMain(m *testing.M) {
	admin := os.Getenv("POC_ADMIN_URL")
	if admin == "" {
		fmt.Println("POC_ADMIN_URL ist nicht gesetzt; Integrationstests übersprungen (siehe README.md).")
		os.Exit(0)
	}
	ctx := context.Background()
	root, err := sql.Open("pgx", admin)
	must(err)
	for _, q := range []string{
		"DROP DATABASE IF EXISTS " + testDB + " WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_tenant_ctx WITH (FORCE)", // Rollen sind clusterweit; PoC-A-DB würde sie blockieren
		"DROP DATABASE IF EXISTS poc_c_e2e WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_f_load WITH (FORCE)",
		"DROP ROLE IF EXISTS daemonica_app", "DROP ROLE IF EXISTS daemonica_worker",
		"DROP ROLE IF EXISTS daemonica_migrator", "DROP ROLE IF EXISTS daemonica_owner",
		"DROP ROLE IF EXISTS daemonica_ctx", "DROP ROLE IF EXISTS daemonica_queue",
		"CREATE DATABASE " + testDB,
	} {
		if _, err := root.ExecContext(ctx, q); err != nil {
			panic(fmt.Errorf("%s: %w", q, err))
		}
	}
	root.Close()

	u, err := url.Parse(admin)
	must(err)
	u.Path = "/" + testDB
	suURL := u.String()
	su, err := sql.Open("pgx", suURL)
	must(err)
	boot, err := os.ReadFile("bootstrap/00_roles.sql")
	must(err)
	_, err = su.ExecContext(ctx, string(boot))
	must(err)
	pw := map[string]string{"daemonica_app": randHex(16), "daemonica_worker": randHex(16), "daemonica_migrator": randHex(16)}
	for role, p := range pw {
		_, err = su.ExecContext(ctx, fmt.Sprintf("ALTER ROLE %s PASSWORD '%s'", role, p))
		must(err)
	}
	su.Close()
	roleURL := func(user string) string {
		r := *u
		r.User = url.UserPassword(user, pw[user])
		return r.String()
	}

	mig, err := sql.Open("pgx", roleURL("daemonica_migrator"))
	must(err)
	goose.SetTableName("meta.goose_db_version")
	must(goose.SetDialect("postgres"))
	goose.SetLogger(goose.NopLogger())
	must(goose.Up(mig, "migrations"))

	key := make([]byte, 32)
	_, err = rand.Read(key)
	must(err)
	signer = tenantctx.Signer{KeyID: "k1", Key: key, TTL: 60 * time.Second}
	conn, err := mig.Conn(ctx)
	must(err)
	_, err = conn.ExecContext(ctx, "SET ROLE daemonica_ctx")
	must(err)
	_, err = conn.ExecContext(ctx, "INSERT INTO ctx.hmac_keys (key_id, secret) VALUES ('k1', $1)", key)
	must(err)
	_, err = conn.ExecContext(ctx, "RESET ROLE")
	must(err)
	conn.Close()
	mig.Close()

	appPool, err = pgxpool.New(ctx, roleURL("daemonica_app")+"&pool_max_conns=10")
	must(err)
	workerPool, err = pgxpool.New(ctx, roleURL("daemonica_worker")+"&pool_max_conns=30")
	must(err)
	suPool, err = pgxpool.New(ctx, suURL+"&pool_max_conns=4")
	must(err)

	for _, q := range []string{
		fmt.Sprintf("INSERT INTO q.tenants VALUES ('%s','Kunde A'),('%s','Kunde B')", tenantA, tenantB),
		fmt.Sprintf("INSERT INTO q.devices VALUES ('%s','%s'),('%s','%s')", tenantA, deviceA, tenantB, deviceB),
	} {
		_, err := suPool.Exec(ctx, q)
		must(err)
	}
	code := m.Run()
	appPool.Close()
	workerPool.Close()
	suPool.Close()
	os.Exit(code)
}
