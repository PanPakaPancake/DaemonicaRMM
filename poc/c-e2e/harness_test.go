package e2e_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gateway"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/c-e2e/pgstore"
)

var (
	agentBin   string
	appPool    *pgxpool.Pool // daemonica_app: Gateway und "Portal"
	workerPool *pgxpool.Pool // daemonica_worker: Wartungsjob expire_commands
	suPool     *pgxpool.Pool // Superuser: nur Seed und Prüfungen
	signer     tenantctx.Signer
	tenantA    = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB    = "bbbbbbbb-0000-4000-8000-000000000002"
	deviceB    = "bbbbbbbb-1111-4000-8000-000000000002"
	testDB     = "poc_c_e2e"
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

// migrationsFS fügt die Migrationen aus PoC C (00001, 00002) und dieses PoC (00003) zusammen.
func migrationsFS() fstest.MapFS {
	fs := fstest.MapFS{}
	for _, dir := range []string{"../c-job-queue/migrations", "migrations"} {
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
		fmt.Println("POC_ADMIN_URL ist nicht gesetzt; Ende-zu-Ende-Tests übersprungen (siehe README.md).")
		os.Exit(0)
	}
	agentBin = os.Getenv("AGENT_BIN")
	if agentBin == "" {
		cmd := exec.Command("cargo", "build", "--quiet")
		cmd.Dir = "../b-agent-comm/agent"
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Println("cargo build fehlgeschlagen:", err)
			os.Exit(1)
		}
		agentBin, _ = filepath.Abs("../b-agent-comm/agent/target/debug/daemonica-poc-agent")
	}

	ctx := context.Background()
	root, err := sql.Open("pgx", admin)
	must(err)
	for _, q := range []string{
		"DROP DATABASE IF EXISTS " + testDB + " WITH (FORCE)",
		// Rollen sind clusterweit; Datenbanken der anderen PoCs würden DROP ROLE blockieren.
		"DROP DATABASE IF EXISTS poc_tenant_ctx WITH (FORCE)",
		"DROP DATABASE IF EXISTS poc_job_queue WITH (FORCE)",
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

	mig, err := sql.Open("pgx", roleURL("daemonica_migrator"))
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
	workerPool, err = pgxpool.New(ctx, roleURL("daemonica_worker")+"&pool_max_conns=2")
	must(err)
	suPool, err = pgxpool.New(ctx, suURL+"&pool_max_conns=4")
	must(err)
	for _, q := range []string{
		fmt.Sprintf("INSERT INTO q.tenants VALUES ('%s','Kunde A'),('%s','Kunde B')", tenantA, tenantB),
		fmt.Sprintf("INSERT INTO q.devices VALUES ('%s','%s')", tenantB, deviceB),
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

// ---------------------------------------------------------------- Fehler-Proxy (wie PoC B)

type proxy struct {
	ln      net.Listener
	target  string
	mu      sync.Mutex
	conns   []net.Conn
	blocked bool
}

func newProxy(t *testing.T, target string) *proxy {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{ln: ln, target: target}
	go p.loop()
	t.Cleanup(func() { ln.Close(); p.Cut() })
	return p
}

func (p *proxy) loop() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		blocked := p.blocked
		p.mu.Unlock()
		if blocked {
			c.Close()
			continue
		}
		up, err := net.Dial("tcp", p.target)
		if err != nil {
			c.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, c, up)
		p.mu.Unlock()
		go func() { io.Copy(up, c); up.Close() }()
		go func() { io.Copy(c, up); c.Close() }()
	}
}

func (p *proxy) Addr() string { return p.ln.Addr().String() }

func (p *proxy) Block(b bool) {
	p.mu.Lock()
	p.blocked = b
	p.mu.Unlock()
}

func (p *proxy) Cut() {
	p.mu.Lock()
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
	p.mu.Unlock()
}

// ---------------------------------------------------------------- Gateway mit PostgreSQL-Store

type env struct {
	hub       *gateway.Hub
	enr       *gateway.Enroller
	store     *pgstore.Store
	grpcProxy *proxy
	wsProxy   *proxy
	caFile    string
}

func startEnv(t *testing.T) *env {
	t.Helper()
	ca, err := pki.NewCA("DaemonicaRMM PoC CA")
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg, err := gateway.ServerTLS(ca, []string{"localhost", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	store := pgstore.New(appPool, signer)
	hub := gateway.NewHub(ca)
	hub.Store = store
	hub.HeartbeatInterval = 500 * time.Millisecond
	// Absichtlich lang: Zustellung innerhalb der Testfristen beweist NOTIFY, nicht Polling.
	hub.PollInterval = time.Minute
	enr := gateway.NewEnroller(ca)
	enr.Register = func(tenant, device string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return store.RegisterDevice(ctx, tenant, device)
	}

	lctx, lcancel := context.WithCancel(context.Background())
	t.Cleanup(lcancel)
	go pgstore.Listen(lctx, appPool, func(_, device string) { hub.Notify(device) })

	gl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := gateway.NewGRPCServer(hub, enr, tlsCfg)
	go gs.Serve(gl)
	t.Cleanup(gs.Stop)

	wl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ws := gateway.NewWSServer(gateway.NewWSHandler(hub, enr), tlsCfg)
	go ws.ServeTLS(wl, "", "")
	t.Cleanup(func() { ws.Close() })

	caFile := filepath.Join(t.TempDir(), "ca.der")
	if err := os.WriteFile(caFile, ca.Cert.Raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// Dem LISTEN einen Moment geben, bevor Tests Befehle einstellen.
	time.Sleep(200 * time.Millisecond)
	return &env{hub: hub, enr: enr, store: store,
		grpcProxy: newProxy(t, gl.Addr().String()), wsProxy: newProxy(t, wl.Addr().String()), caFile: caFile}
}

func (e *env) cutAll() {
	e.grpcProxy.Cut()
	e.wsProxy.Cut()
}

func (e *env) blockAll(b bool) {
	e.grpcProxy.Block(b)
	e.wsProxy.Block(b)
}

// ---------------------------------------------------------------- Agent-Prozess (wie PoC B)

type agentProc struct {
	events chan map[string]any
	mu     sync.Mutex
	all    []map[string]any
}

func (e *env) runAgent(t *testing.T, args ...string) *agentProc {
	t.Helper()
	base := []string{"--grpc", e.grpcProxy.Addr(), "--ws", e.wsProxy.Addr(), "--server-name", "localhost",
		"--ca", e.caFile, "--state", t.TempDir(), "--backoff-base-ms", "100", "--backoff-max-ms", "800"}
	cmd := exec.Command(agentBin, append(base, args...)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	a := &agentProc{events: make(chan map[string]any, 1000)}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				a.mu.Lock()
				a.all = append(a.all, ev)
				a.mu.Unlock()
				a.events <- ev
			}
		}
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return a
}

func (a *agentProc) waitFor(t *testing.T, d time.Duration, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev := <-a.events:
			if pred(ev) {
				return ev
			}
		case <-timeout:
			a.mu.Lock()
			defer a.mu.Unlock()
			t.Fatalf("agent event not seen within %s; events so far: %v", d, a.all)
			return nil
		}
	}
}

func (a *agentProc) count(kind, id string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, e := range a.all {
		if e["event"] == kind && (id == "" || e["id"] == id) {
			n++
		}
	}
	return n
}

func ev(kind string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["event"] == kind }
}

func evID(kind, id string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["event"] == kind && m["id"] == id }
}
