package load_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gateway"
	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/c-e2e/pgstore"
)

// simProc startet loadsim und liest seine Zählerzeilen.
type simProc struct {
	mu    sync.Mutex
	last  map[string]int64
	stdin io.WriteCloser
	cmd   *exec.Cmd
}

func startSim(t *testing.T, args ...string) *simProc {
	t.Helper()
	cmd := exec.Command(simBin, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &simProc{last: map[string]int64{}, stdin: in, cmd: cmd}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			var m map[string]int64
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				s.mu.Lock()
				s.last = m
				s.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return s
}

func (s *simProc) get(k string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last[k]
}

// until wartet, bis cond wahr ist, und liefert die Dauer.
func until(t *testing.T, what string, d time.Duration, cond func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !cond() {
		if time.Since(start) > d {
			t.Fatalf("%s: nicht erreicht innerhalb %s", what, d)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return time.Since(start)
}

func heapMB() float64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return float64(ms.HeapInuse+ms.StackInuse) / (1 << 20)
}

type report struct {
	rows [][2]string
}

func (r *report) add(k string, format string, args ...any) {
	r.rows = append(r.rows, [2]string{k, fmt.Sprintf(format, args...)})
}

func (r *report) log(t *testing.T) {
	var b strings.Builder
	b.WriteString("\n| Messgröße | Wert |\n| --- | --- |\n")
	for _, row := range r.rows {
		fmt.Fprintf(&b, "| %s | %s |\n", row[0], row[1])
	}
	t.Log(b.String())
	if p := os.Getenv("POC_LOAD_REPORT"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "\n### %s\n%s", t.Name(), b.String())
			f.Close()
		}
	}
}

// countingStore zählt Store-Aufrufe; jeder Aufruf ist genau eine DB-Transaktion.
// (pg_stat_database ist hier ungeeignet: Backends melden Zähler verzögert.)
type countingStore struct {
	gateway.Store
	calls atomic.Int64
}

func (c *countingStore) SessionStarted(ctx context.Context, id pki.Identity) error {
	c.calls.Add(1)
	return c.Store.SessionStarted(ctx, id)
}

func (c *countingStore) Due(ctx context.Context, id pki.Identity, limit int) ([]*pb.Command, error) {
	c.calls.Add(1)
	return c.Store.Due(ctx, id, limit)
}

func (c *countingStore) Result(ctx context.Context, id pki.Identity, r *pb.CommandResult) (bool, error) {
	c.calls.Add(1)
	return c.Store.Result(ctx, id, r)
}

// TestAgentLoad: Enrollment-Sturm, Verbindungs-Sturm, Leerlauf mit Heartbeats,
// Befehlsschub und Wiederverbindungs-Sturm mit N simulierten Agents.
// Skalierung über Umgebungsvariablen (README, Abschnitt 4).
func TestAgentLoad(t *testing.T) {
	n := envInt("POC_LOAD_AGENTS", 300)
	tenantsN := envInt("POC_LOAD_TENANTS", 20)
	hbInt := envDur("POC_LOAD_HEARTBEAT", time.Second)
	pollInt := envDur("POC_LOAD_POLL", 5*time.Second)
	idle := envDur("POC_LOAD_IDLE", 10*time.Second)
	ctx := context.Background()
	rep := &report{}
	rep.add("Agents / Mandanten", "%d / %d", n, tenantsN)
	rep.add("Heartbeat-Intervall / Poll-Intervall", "%s / %s", hbInt, pollInt)
	rep.add("CPU-Kerne (gemeinsam für Gateway, Simulator, PostgreSQL)", "%d", runtime.NumCPU())

	tenants := seedTenants(t, "f0000000", tenantsN)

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
	cs := &countingStore{Store: store}
	hub.Store = cs
	hub.HeartbeatInterval = hbInt
	hub.PollInterval = pollInt
	enr := gateway.NewEnroller(ca)
	enr.Register = func(tenant, device string) error {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return store.RegisterDevice(c, tenant, device)
	}
	lctx, lcancel := context.WithCancel(ctx)
	defer lcancel()
	go pgstore.Listen(lctx, appPool, func(_, device string) { hub.Notify(device) })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	var gsMu sync.Mutex
	gs := gateway.NewGRPCServer(hub, enr, tlsCfg)
	go gs.Serve(ln)
	t.Cleanup(func() { gsMu.Lock(); gs.Stop(); gsMu.Unlock() })

	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.der")
	if err := os.WriteFile(caFile, ca.Cert.Raw, 0o600); err != nil {
		t.Fatal(err)
	}
	toks := make([]string, n)
	for i := range toks {
		toks[i] = enr.NewToken(tenants[i%tenantsN], time.Hour)
	}
	tokFile := filepath.Join(dir, "tokens.txt")
	if err := os.WriteFile(tokFile, []byte(strings.Join(toks, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	baseHeap, baseG := heapMB(), runtime.NumGoroutine()

	// 1. Enrollment-Sturm (100 parallel) und 2. Verbindungs-Sturm (alle gleichzeitig).
	start := time.Now()
	sim := startSim(t, "--addr", addr, "--ca", caFile, "--tokens", tokFile,
		"--backoff-base", "500ms", "--backoff-max", "10s", "--enroll-concurrency", "100")
	until(t, "enrollment", 10*time.Minute, func() bool { return sim.get("enrolled")+sim.get("enroll_failed") == int64(n) })
	dEnroll := time.Since(start)
	if f := sim.get("enroll_failed"); f != 0 {
		t.Fatalf("%d enrollments failed", f)
	}
	rep.add("Enrollment aller Agents (100 parallel, inkl. Schlüsselerzeugung und DB-Eintrag)", "%s (%.0f/s)", dEnroll.Round(time.Millisecond), float64(n)/dEnroll.Seconds())
	cStart := time.Now()
	until(t, "connect storm", 10*time.Minute, func() bool { return hub.SessionCount() == n })
	dConnect := time.Since(cStart)
	rep.add("Verbindungs-Sturm: alle Sitzungen aktiv nach", "%s (%.0f/s), Fehlversuche %d", dConnect.Round(time.Millisecond), float64(n)/dConnect.Seconds(), sim.get("connect_failed"))

	time.Sleep(time.Second)
	heap, g := heapMB(), runtime.NumGoroutine()
	rep.add("Gateway-Speicher pro Sitzung (Heap + Stacks)", "%.1f KiB (gesamt %.0f MiB)", (heap-baseHeap)*1024/float64(n), heap)
	rep.add("Goroutinen pro Sitzung (Gateway, inkl. gRPC)", "%.1f", float64(g-baseG)/float64(n))

	// 3. Leerlauf: nur Heartbeats und Sicherheits-Polling.
	cpu0, x0, hb0, w0 := cpuSelf(), cs.calls.Load(), sim.get("heartbeats"), time.Now()
	time.Sleep(idle)
	wall := time.Since(w0)
	cpu, xacts, hbs := cpuSelf()-cpu0, cs.calls.Load()-x0, sim.get("heartbeats")-hb0
	rep.add("Leerlauf: Heartbeats/s", "%.0f", float64(hbs)/wall.Seconds())
	rep.add("Leerlauf: Gateway-CPU", "%.2f Kerne", cpu.Seconds()/wall.Seconds())
	rep.add("Leerlauf: DB-Transaktionen/s durch Polling", "%.0f (Agents/Poll-Intervall = %.0f)", float64(xacts)/wall.Seconds(), float64(n)/pollInt.Seconds())
	if hub.SessionCount() != n || sim.get("disconnects") != 0 {
		t.Fatalf("sessions dropped while idle: active=%d disconnects=%d", hub.SessionCount(), sim.get("disconnects"))
	}

	// 4. Befehlsschub: ein Befehl je Gerät, pro Mandant in einer Transaktion eingestellt.
	bStart := time.Now()
	for _, tenant := range tenants {
		err := signer.InTx(ctx, appPool, []string{tenant}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `
				INSERT INTO q.agent_commands (tenant_id, device_id, kind, payload, expires_at)
				SELECT tenant_id, id, 'echo', '{"load":true}', now() + interval '1 hour' FROM q.devices WHERE tenant_id = $1`, tenant)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	dInsert := time.Since(bStart)
	var done int
	dBurst := until(t, "command burst", 5*time.Minute, func() bool {
		_ = suPool.QueryRow(ctx, `SELECT count(*) FROM q.agent_commands WHERE status = 'succeeded'`).Scan(&done)
		return done == n
	})
	var p50, p95, p99, pmax float64
	var multi int
	if err := suPool.QueryRow(ctx, `
		SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY ms), percentile_cont(0.95) WITHIN GROUP (ORDER BY ms),
		       percentile_cont(0.99) WITHIN GROUP (ORDER BY ms), max(ms),
		       (SELECT count(*) FROM q.agent_commands WHERE delivery_attempts <> 1)
		FROM (SELECT extract(epoch FROM finished_at - created_at) * 1000 AS ms FROM q.agent_commands) s`).
		Scan(&p50, &p95, &p99, &pmax, &multi); err != nil {
		t.Fatal(err)
	}
	rep.add("Befehlsschub: Einstellen (alle Mandanten)", "%s", dInsert.Round(time.Millisecond))
	rep.add("Befehlsschub: alle Ergebnisse in der DB nach", "%s (%.0f Befehle/s)", (dInsert + dBurst).Round(time.Millisecond), float64(n)/(dInsert+dBurst).Seconds())
	rep.add("Befehlslatenz Einstellen → Ergebnis (p50 / p95 / p99 / max)", "%.0f / %.0f / %.0f / %.0f ms", p50, p95, p99, pmax)
	rep.add("Befehle mit mehr als einer Zustellung", "%d", multi)
	if multi != 0 {
		t.Fatalf("%d commands delivered more than once", multi)
	}

	// 5. Wiederverbindungs-Sturm: Gateway fällt 2 s aus, alle Verbindungen brechen ab.
	gsMu.Lock()
	gs.Stop()
	gsMu.Unlock()
	until(t, "sessions gone", time.Minute, func() bool { return hub.SessionCount() == 0 })
	time.Sleep(2 * time.Second)
	ln2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	f0 := sim.get("connect_failed")
	gsMu.Lock()
	gs = gateway.NewGRPCServer(hub, enr, tlsCfg)
	go func(s *grpc.Server) { _ = s.Serve(ln2) }(gs)
	gsMu.Unlock()
	dRe := until(t, "reconnect storm", 10*time.Minute, func() bool { return hub.SessionCount() == n })
	rep.add("Wiederverbindungs-Sturm nach 2 s Ausfall: alle Sitzungen wieder aktiv nach", "%s, Fehlversuche %d (Backoff 0,5–10 s, Full Jitter)", dRe.Round(time.Millisecond), sim.get("connect_failed")-f0)
	rep.log(t)
}
