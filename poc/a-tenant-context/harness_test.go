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

// Testumgebung. Alle Zugangsdaten werden pro Testlauf zufällig erzeugt.
var (
	appPool *pgxpool.Pool // daemonica_app: Laufzeitrolle, unterliegt RLS
	migPool *pgxpool.Pool // daemonica_migrator: Besitzer, unterliegt durch FORCE ebenfalls RLS
	suPool  *pgxpool.Pool // Superuser: nur für Seed-Daten und Prüfungen
	signer  tenantctx.Signer
	tenantA = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB = "bbbbbbbb-0000-4000-8000-000000000002"
	tenantC = "cccccccc-0000-4000-8000-000000000003"
	deviceA = "aaaaaaaa-1111-4000-8000-000000000001"
	deviceB = "bbbbbbbb-1111-4000-8000-000000000002"
	testDB  = "poc_tenant_ctx"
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
	// Superuser-Verbindung zu einer WEGWERF-Datenbankinstanz, z. B. aus docker-compose.yml:
	// postgres://postgres:<passwort>@127.0.0.1:55432/postgres?sslmode=disable
	admin := os.Getenv("POC_ADMIN_URL")
	if admin == "" {
		fmt.Println("POC_ADMIN_URL ist nicht gesetzt; Integrationstests übersprungen (siehe README.md).")
		os.Exit(0)
	}
	ctx := context.Background()

	// 1. Frische Datenbank und Rollen.
	root, err := sql.Open("pgx", admin)
	must(err)
	for _, q := range []string{
		"DROP DATABASE IF EXISTS " + testDB + " WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_job_queue WITH (FORCE)", // Rollen sind clusterweit; PoC-C-DB würde sie blockieren
		"DROP DATABASE IF EXISTS poc_c_e2e WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_f_load WITH (FORCE)",
		"DROP ROLE IF EXISTS daemonica_app", "DROP ROLE IF EXISTS daemonica_migrator",
		"DROP ROLE IF EXISTS daemonica_owner", "DROP ROLE IF EXISTS daemonica_ctx",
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
	appPW, migPW := randHex(16), randHex(16)
	_, err = su.ExecContext(ctx, fmt.Sprintf("ALTER ROLE daemonica_app PASSWORD '%s'", appPW))
	must(err)
	_, err = su.ExecContext(ctx, fmt.Sprintf("ALTER ROLE daemonica_migrator PASSWORD '%s'", migPW))
	must(err)
	su.Close()

	roleURL := func(user, pw string) string {
		r := *u
		r.User = url.UserPassword(user, pw)
		return r.String()
	}

	// 2. Migrationen als Migrator (kein Superuser) mit Goose.
	mig, err := sql.Open("pgx", roleURL("daemonica_migrator", migPW))
	must(err)
	goose.SetTableName("meta.goose_db_version")
	must(goose.SetDialect("postgres"))
	goose.SetLogger(goose.NopLogger())
	must(goose.Up(mig, "migrations"))

	// 3. HMAC-Schlüssel: liegt im Backend (hier: Testvariable) und in ctx.hmac_keys.
	key := make([]byte, 32)
	_, err = rand.Read(key)
	must(err)
	signer = tenantctx.Signer{KeyID: "k1", Key: key, TTL: 60 * time.Second}
	conn, err := mig.Conn(ctx)
	must(err)
	for _, q := range []string{"SET ROLE daemonica_ctx", "INSERT INTO ctx.hmac_keys (key_id, secret) VALUES ('k1', $1)", "RESET ROLE"} {
		args := []any{}
		if len(q) > 20 && q[:6] == "INSERT" {
			args = append(args, key)
		}
		_, err = conn.ExecContext(ctx, q, args...)
		must(err)
	}
	conn.Close()
	mig.Close()

	appPool, err = pgxpool.New(ctx, roleURL("daemonica_app", appPW)+"&pool_max_conns=10")
	must(err)
	migPool, err = pgxpool.New(ctx, roleURL("daemonica_migrator", migPW)+"&pool_max_conns=2")
	must(err)
	suPool, err = pgxpool.New(ctx, suURL+"&pool_max_conns=4")
	must(err)

	seed(ctx)
	code := m.Run()
	appPool.Close()
	migPool.Close()
	suPool.Close()
	os.Exit(code)
}

// seed legt als Superuser (umgeht RLS) zwei Mandanten mit je einem Gerät und Job an.
func seed(ctx context.Context) {
	for _, schema := range []string{"v1", "v2"} {
		for _, q := range []string{
			fmt.Sprintf("INSERT INTO %s.tenants VALUES ('%s','Kunde A'),('%s','Kunde B'),('%s','Kunde C')", schema, tenantA, tenantB, tenantC),
			fmt.Sprintf("INSERT INTO %s.devices (tenant_id,id,hostname) VALUES ('%s','%s','pc-a'),('%s','%s','pc-b')", schema, tenantA, deviceA, tenantB, deviceB),
			fmt.Sprintf("INSERT INTO %s.jobs (tenant_id,device_id,action) VALUES ('%s','%s','inventory'),('%s','%s','inventory')", schema, tenantA, deviceA, tenantB, deviceB),
		} {
			_, err := suPool.Exec(ctx, q)
			must(err)
		}
	}
}
