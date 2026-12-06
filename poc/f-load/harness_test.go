package load_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
)

var (
	simBin  string
	appPool *pgxpool.Pool // daemonica_app
	suPool  *pgxpool.Pool // Superuser: Seed, Messungen
	migURL  string        // daemonica_migrator: Partitionen anlegen
	signer  tenantctx.Signer
	testDB  = "poc_f_load"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, err := rand.Read(b)
	must(err)
	return hex.EncodeToString(b)
}

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

func envDur(name string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

func migrationsFS() fstest.MapFS {
	fs := fstest.MapFS{}
	for _, dir := range []string{"../c-job-queue/migrations", "../c-e2e/migrations", "migrations"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
		must(err)
		for _, f := range files {
			b, err := os.ReadFile(f)
			must(err)
			fs[filepath.Base(f)] = &fstest.MapFile{Data: b}
		}
	}
	return fs
}

func TestMain(m *testing.M) {
	admin := os.Getenv("POC_ADMIN_URL")
	if admin == "" {
		fmt.Println("POC_ADMIN_URL ist nicht gesetzt; Lasttests übersprungen (siehe README.md).")
		os.Exit(0)
	}
	// Viele Verbindungen brauchen viele Dateideskriptoren (Gateway und Simulator).
	var lim syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim) == nil && lim.Cur < lim.Max {
		lim.Cur = lim.Max
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim)
	}

	// POC_LOADSIM_BIN: vorgebauter Simulator (VPS-Paket ohne Go-Toolchain, siehe vps/).
	if simBin = os.Getenv("POC_LOADSIM_BIN"); simBin == "" {
		dir, err := os.MkdirTemp("", "loadsim")
		must(err)
		defer os.RemoveAll(dir)
		simBin = filepath.Join(dir, "loadsim")
		build := exec.Command("go", "build", "-o", simBin, "./cmd/loadsim")
		build.Stdout, build.Stderr = os.Stdout, os.Stderr
		must(build.Run())
	} else if _, err := os.Stat(simBin); err != nil {
		panic(fmt.Errorf("POC_LOADSIM_BIN: %w", err))
	}

	ctx := context.Background()
	root, err := sql.Open("pgx", admin)
	must(err)
	for _, q := range []string{
		"DROP DATABASE IF EXISTS " + testDB + " WITH (FORCE)",
		// Rollen sind clusterweit; Datenbanken der anderen PoCs würden DROP ROLE blockieren.
		"DROP DATABASE IF EXISTS poc_tenant_ctx WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_job_queue WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_c_e2e WITH (FORCE)",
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
	boot, err := os.ReadFile("../c-job-queue/bootstrap/00_roles.sql")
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
	migURL = roleURL("daemonica_migrator")

	mig, err := sql.Open("pgx", migURL)
	must(err)
	goose.SetBaseFS(migrationsFS())
	goose.SetTableName("meta.goose_db_version")
	must(goose.SetDialect("postgres"))
	goose.SetLogger(goose.NopLogger())
	must(goose.Up(mig, "."))

	key := make([]byte, 32)
	_, err = rand.Read(key)
	must(err)
	signer = tenantctx.Signer{KeyID: "k1", Key: key, TTL: 60 * time.Second}
	conn, err := mig.Conn(ctx)
	must(err)
	for _, q := range []string{"SET ROLE daemonica_ctx", "INSERT INTO ctx.hmac_keys (key_id, secret) VALUES ('k1', $1)", "RESET ROLE"} {
		args := []any{}
		if q[0] == 'I' {
			args = append(args, key)
		}
		_, err = conn.ExecContext(ctx, q, args...)
		must(err)
	}
	conn.Close()
	mig.Close()

	appPool, err = pgxpool.New(ctx, roleURL("daemonica_app")+"&pool_max_conns="+strconv.Itoa(envInt("POC_LOAD_DB_CONNS", 20)))
	must(err)
	suPool, err = pgxpool.New(ctx, suURL+"&pool_max_conns=4")
	must(err)
	code := m.Run()
	appPool.Close()
	suPool.Close()
	os.Exit(code)
}

// seedTenants legt n Mandanten an und liefert ihre IDs.
func seedTenants(t *testing.T, prefix string, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s-0000-4000-8000-%012d", prefix, i)
		if _, err := suPool.Exec(context.Background(), `INSERT INTO q.tenants VALUES ($1, $2)`, ids[i], "Lasttest "+ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// cpuSelf liefert die CPU-Zeit (user+sys) dieses Prozesses.
func cpuSelf() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
