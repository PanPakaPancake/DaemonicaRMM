package load_test

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gateway"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/c-e2e/pgstore"
)

// Kapazitätsmessung (Phase-1-Vorarbeit zu E-02 und E-04).
//
// Normalbetrieb des Referenzprofils mit N Geräten, alle online (strenger als die
// angenommenen 80 %): Heartbeat 30 s, Sicherheits-Polling 60 s, je Gerät eine
// Messwertzeile pro Minute im kompakten Format (20 Sensoren), vom Gateway alle 5 s je
// Mandant gebündelt geschrieben. Gemessen wird getrennt:
//   - Server = dieser Testprozess (Gateway, Messwert-Schreiber) + alle PostgreSQL-Prozesse
//   - Simulator (gehört im Betrieb nicht zum Server)
// Danach: Kosten der 5-Minuten- und Stundenverdichtung und Platz je Zeile.

const sensors = 20

type capResult struct {
	N                int
	Window           time.Duration
	ServerCores      float64
	GatewayCores     float64
	PGCores          float64
	SimCores         float64
	GatewayRSSMiB    float64
	PGPssMiB         float64
	RowsPerSec       float64
	InsertP95ms      float64
	InsertErrors     int64
	HeartbeatsPerSec float64
	Rollup5mSec      float64
	Rollup5mRows     int64
	Rollup1hSec      float64
	Rollup1hRows     int64
	RawBytesPerRow   float64
	AggBytesPerRow   float64
	SessionsDropped  int64
	PGConnectionsMax int
	LoadAvg1         string
}

var capResults []capResult

func TestCapacity(t *testing.T) {
	var sizes []int
	for _, s := range strings.Split(os.Getenv("POC_CAP_DEVICES"), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 {
			sizes = append(sizes, n)
		}
	}
	if len(sizes) == 0 {
		sizes = []int{500}
	}
	window := envDur("POC_CAP_WINDOW", time.Minute)
	createCompactPartitions(t)
	for _, n := range sizes {
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) { capacityRun(t, n, window) })
	}
	var b strings.Builder
	b.WriteString("\n| Geräte | Server-CPU gesamt | davon Gateway + Schreiber | davon PostgreSQL | Simulator-CPU | Gateway-RSS | PostgreSQL-PSS | Messwertzeilen/s | Schreib-p95 | Verdichtung 5 min | Verdichtung 1 h | Platz je Rohzeile | Platz je Verdichtungszeile |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range capResults {
		fmt.Fprintf(&b, "| %d | %.2f Kerne | %.2f | %.2f | %.2f | %.0f MiB | %.0f MiB | %.0f | %.0f ms | %.1f s (%d Zeilen) | %.2f s (%d Zeilen) | %.0f B | %.0f B |\n",
			r.N, r.ServerCores, r.GatewayCores, r.PGCores, r.SimCores, r.GatewayRSSMiB, r.PGPssMiB, r.RowsPerSec, r.InsertP95ms,
			r.Rollup5mSec, r.Rollup5mRows, r.Rollup1hSec, r.Rollup1hRows, r.RawBytesPerRow, r.AggBytesPerRow)
	}
	t.Log(b.String())
	if p := os.Getenv("POC_LOAD_REPORT"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintf(f, "\n### TestCapacity (Fenster %s)\n%s", window, b.String())
			f.Close()
		}
	}
}

// createCompactPartitions: Tagespartitionen (Rohwerte) und Monatspartitionen (Verdichtung).
func createCompactPartitions(t *testing.T) {
	t.Helper()
	db, err := sql.Open("pgx", migURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := context.Background()
	exec := func(q string) {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("SET ROLE daemonica_owner")
	day := time.Now().UTC().Truncate(24 * time.Hour)
	for d := -1; d <= 1; d++ {
		from := day.AddDate(0, 0, d)
		exec(fmt.Sprintf(`CREATE TABLE IF NOT EXISTS tm.samples_raw_%s PARTITION OF tm.samples_raw FOR VALUES FROM ('%s') TO ('%s')`,
			from.Format("20060102"), from.Format(time.RFC3339), from.AddDate(0, 0, 1).Format(time.RFC3339)))
	}
	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for m := -1; m <= 1; m++ {
		from := month.AddDate(0, m, 0)
		for _, tbl := range []string{"samples_5m", "samples_1h"} {
			exec(fmt.Sprintf(`CREATE TABLE IF NOT EXISTS tm.%s_%s PARTITION OF tm.%s FOR VALUES FROM ('%s') TO ('%s')`,
				tbl, from.Format("200601"), tbl, from.Format(time.RFC3339), from.AddDate(0, 1, 0).Format(time.RFC3339)))
		}
	}
	exec("RESET ROLE")
}

type dev struct{ tenant, id string }

// --- CPU- und Speichermessung über /proc ------------------------------------

const clkTck = 100.0 // Linux USER_HZ

func procStat(pid string) (comm string, utime, stime, cutime, cstime float64, ok bool) {
	b, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return "", 0, 0, 0, 0, false
	}
	s := string(b)
	l, r := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if l < 0 || r < 0 {
		return "", 0, 0, 0, 0, false
	}
	comm = s[l+1 : r]
	f := strings.Fields(s[r+2:])
	if len(f) < 15 {
		return "", 0, 0, 0, 0, false
	}
	p := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v / clkTck }
	// Felder ab Feld 3 (state): utime=14, stime=15, cutime=16, cstime=17 → Index 11..14
	return comm, p(11), p(12), p(13), p(14), true
}

// pgCPU summiert die CPU-Zeit aller PostgreSQL-Prozesse. Beendete Backends zählen über
// cutime/cstime des Postmasters mit.
func pgCPU() (float64, []string) {
	entries, _ := os.ReadDir("/proc")
	var total float64
	var pids []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		comm, u, s, cu, cs, ok := procStat(e.Name())
		if !ok || !strings.HasPrefix(comm, "postgres") {
			continue
		}
		total += u + s + cu + cs
		pids = append(pids, e.Name())
	}
	return total, pids
}

func pidCPU(pid int) float64 {
	_, u, s, _, _, _ := procStat(strconv.Itoa(pid))
	return u + s
}

func procKB(pid, file, key string) float64 {
	f, err := os.Open("/proc/" + pid + "/" + file)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), key+":"); ok {
			kb, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 64)
			return kb
		}
	}
	return 0
}

// ---------------------------------------------------------------------------

func capacityRun(t *testing.T, n int, window time.Duration) {
	ctx := context.Background()
	tenantsN := envInt("POC_LOAD_TENANTS", 50)
	tenants := seedTenants(t, fmt.Sprintf("c%07x", n), tenantsN)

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
	hub.HeartbeatInterval = 30 * time.Second
	hub.PollInterval = 60 * time.Second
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
	gs := gateway.NewGRPCServer(hub, enr, tlsCfg)
	go gs.Serve(ln)
	defer gs.Stop()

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
	sim := startSim(t, "--addr", ln.Addr().String(), "--ca", caFile, "--tokens", tokFile,
		"--backoff-base", "500ms", "--backoff-max", "10s", "--enroll-concurrency", "100")
	until(t, "enrollment", 15*time.Minute, func() bool { return sim.get("enrolled")+sim.get("enroll_failed") == int64(n) })
	if f := sim.get("enroll_failed"); f != 0 {
		t.Fatalf("%d enrollments failed", f)
	}
	until(t, "connect", 15*time.Minute, func() bool { return hub.SessionCount() == n })

	// Geräte dieser Runde
	var devs []dev
	rows, err := suPool.Query(ctx, `SELECT tenant_id::text, id::text FROM q.devices WHERE tenant_id = ANY($1::uuid[])`, tenants)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var d dev
		if err := rows.Scan(&d.tenant, &d.id); err != nil {
			t.Fatal(err)
		}
		devs = append(devs, d)
	}
	rows.Close()
	if len(devs) != n {
		t.Fatalf("devices: %d, erwartet %d", len(devs), n)
	}

	// Messwert-Schreiber: 12 Gruppen; jede Gruppe meldet einmal pro Minute (alle 5 s eine
	// Gruppe), gebündelt je Mandant in einer Transaktion. 4 parallele Schreiber.
	var inserted, insErr atomic.Int64
	var latMu sync.Mutex
	var lats []time.Duration
	wctx, wcancel := context.WithCancel(ctx)
	var wwg sync.WaitGroup
	wwg.Add(1)
	go func() {
		defer wwg.Done()
		tk := time.NewTicker(5 * time.Second)
		defer tk.Stop()
		for tick := 0; ; tick++ {
			select {
			case <-wctx.Done():
				return
			case now := <-tk.C:
				minute := now.UTC().Truncate(time.Minute)
				byTenant := map[string][]string{}
				for i, d := range devs {
					if i%12 == tick%12 {
						byTenant[d.tenant] = append(byTenant[d.tenant], d.id)
					}
				}
				jobs := make(chan [2]any, len(byTenant))
				for tn, ids := range byTenant {
					jobs <- [2]any{tn, ids}
				}
				close(jobs)
				var g sync.WaitGroup
				for range 4 {
					g.Add(1)
					go func() {
						defer g.Done()
						for j := range jobs {
							tn, ids := j[0].(string), j[1].([]string)
							t0 := time.Now()
							err := insertCompact(wctx, tn, ids, minute)
							if err != nil {
								if wctx.Err() == nil {
									insErr.Add(1)
								}
								continue
							}
							inserted.Add(int64(len(ids)))
							latMu.Lock()
							lats = append(lats, time.Since(t0))
							latMu.Unlock()
						}
					}()
				}
				g.Wait()
			}
		}
	}()

	time.Sleep(envDur("POC_CAP_WARMUP", 30*time.Second))
	runtime.GC()
	latMu.Lock()
	lats = lats[:0]
	latMu.Unlock()
	simPid := sim.cmd.Process.Pid
	c0, p0, s0, r0, h0, d0 := cpuSelf(), func() float64 { v, _ := pgCPU(); return v }(), pidCPU(simPid), inserted.Load(), sim.get("heartbeats"), sim.get("disconnects")
	maxConns := 0
	w0 := time.Now()
	for time.Since(w0) < window {
		time.Sleep(5 * time.Second)
		var c int
		_ = suPool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()`).Scan(&c)
		maxConns = max(maxConns, c)
	}
	wall := time.Since(w0)
	c1, s1, r1, h1, d1 := cpuSelf(), pidCPU(simPid), inserted.Load(), sim.get("heartbeats"), sim.get("disconnects")
	p1, pgPids := pgCPU()
	res := capResult{N: n, Window: wall}
	res.GatewayCores = (c1 - c0).Seconds() / wall.Seconds()
	res.PGCores = (p1 - p0) / wall.Seconds()
	res.ServerCores = res.GatewayCores + res.PGCores
	res.SimCores = (s1 - s0) / wall.Seconds()
	res.RowsPerSec = float64(r1-r0) / wall.Seconds()
	res.HeartbeatsPerSec = float64(h1-h0) / wall.Seconds()
	res.SessionsDropped = d1 - d0
	res.PGConnectionsMax = maxConns
	res.GatewayRSSMiB = procKB("self", "status", "VmRSS") / 1024
	for _, p := range pgPids {
		res.PGPssMiB += procKB(p, "smaps_rollup", "Pss") / 1024
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		res.LoadAvg1 = strings.Fields(string(b))[0]
	}
	latMu.Lock()
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	if len(lats) > 0 {
		res.InsertP95ms = float64(lats[int(0.95*float64(len(lats)-1))].Microseconds()) / 1000
	}
	latMu.Unlock()
	res.InsertErrors = insErr.Load()
	wcancel()
	wwg.Wait()

	// Verdichtung: volle 5 Minuten Rohwerte für alle Geräte dieser Runde nachtragen
	// (damit das Intervall unabhängig vom Messfenster vollständig ist), dann verdichten.
	bucket := time.Now().UTC().Add(-time.Hour).Truncate(time.Hour) // eine Stunde zurück: kein Konflikt mit laufenden Daten
	byTenant := map[string][]string{}
	for _, d := range devs {
		byTenant[d.tenant] = append(byTenant[d.tenant], d.id)
	}
	for m := 0; m < 60; m++ { // eine ganze Stunde, damit auch die Stundenverdichtung voll ist
		for tn, ids := range byTenant {
			if err := insertCompact(ctx, tn, ids, bucket.Add(time.Duration(m)*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
	}
	pr0, _ := pgCPU()
	r5 := time.Now()
	var rows5 int64
	for tn := range byTenant {
		k, err := rollup5m(ctx, tn, bucket)
		if err != nil {
			t.Fatal(err)
		}
		rows5 += k
	}
	res.Rollup5mSec = time.Since(r5).Seconds()
	res.Rollup5mRows = rows5
	// Für die Stundenverdichtung alle 12 Fünf-Minuten-Intervalle der Stunde füllen.
	for b := 1; b < 12; b++ {
		for tn := range byTenant {
			if _, err := rollup5m(ctx, tn, bucket.Add(time.Duration(b)*5*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
	}
	r1h := time.Now()
	var rows1h int64
	for tn := range byTenant {
		k, err := rollup1h(ctx, tn, bucket)
		if err != nil {
			t.Fatal(err)
		}
		rows1h += k
	}
	res.Rollup1hSec = time.Since(r1h).Seconds()
	res.Rollup1hRows = rows1h
	pr1, _ := pgCPU()
	if rows5 != int64(n) || rows1h != int64(n) {
		t.Fatalf("Verdichtung unvollständig: 5m=%d 1h=%d, erwartet %d", rows5, rows1h, n)
	}
	// Idempotenz: zweiter Lauf fügt nichts hinzu.
	for tn := range byTenant {
		if k, err := rollup5m(ctx, tn, bucket); err != nil || k != 0 {
			t.Fatalf("Verdichtung nicht idempotent: %d, %v", k, err)
		}
	}

	// Platz je Zeile (Tabelle + Index), über alle bisherigen Runden
	var rawBytes, rawRows, aggBytes, aggRows float64
	if err := suPool.QueryRow(ctx, `
		SELECT (SELECT sum(pg_total_relation_size(c.oid)) FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid WHERE i.inhparent = 'tm.samples_raw'::regclass),
		       (SELECT count(*) FROM tm.samples_raw),
		       (SELECT sum(pg_total_relation_size(c.oid)) FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid WHERE i.inhparent = 'tm.samples_5m'::regclass),
		       (SELECT count(*) FROM tm.samples_5m)`).Scan(&rawBytes, &rawRows, &aggBytes, &aggRows); err != nil {
		t.Fatal(err)
	}
	res.RawBytesPerRow = rawBytes / rawRows
	res.AggBytesPerRow = aggBytes / aggRows

	rep := &report{}
	rep.add("Geräte / Mandanten", "%d / %d (alle online)", n, tenantsN)
	rep.add("Messfenster", "%s", wall.Round(time.Second))
	rep.add("Server-CPU gesamt (Gateway + Schreiber + PostgreSQL)", "%.2f Kerne", res.ServerCores)
	rep.add("davon Gateway und Messwert-Schreiber", "%.2f Kerne", res.GatewayCores)
	rep.add("davon PostgreSQL", "%.2f Kerne", res.PGCores)
	rep.add("Simulator-CPU (nicht Teil des Servers)", "%.2f Kerne", res.SimCores)
	rep.add("Gateway-Prozess RSS", "%.0f MiB", res.GatewayRSSMiB)
	rep.add("PostgreSQL PSS (alle Prozesse)", "%.0f MiB", res.PGPssMiB)
	rep.add("Heartbeats/s", "%.0f", res.HeartbeatsPerSec)
	rep.add("Messwertzeilen/s (kompakt, 20 Sensoren)", "%.0f (Soll %.0f)", res.RowsPerSec, float64(n)/60)
	rep.add("Schreiblatenz je Mandanten-Bündel p95", "%.0f ms, Fehler %d", res.InsertP95ms, res.InsertErrors)
	rep.add("Sitzungsabbrüche im Fenster", "%d", res.SessionsDropped)
	rep.add("DB-Verbindungen (max.)", "%d", res.PGConnectionsMax)
	rep.add("Load average (1 min) am Ende", "%s", res.LoadAvg1)
	rep.add("Verdichtung 5 min (alle Mandanten)", "%.2f s für %d Geräte", res.Rollup5mSec, rows5)
	rep.add("Verdichtung 1 h (alle Mandanten)", "%.2f s für %d Geräte", res.Rollup1hSec, rows1h)
	rep.add("PostgreSQL-CPU für Nachtragen und Verdichtung", "%.1f s", pr1-pr0)
	rep.add("Platz je Rohzeile / je Verdichtungszeile (inkl. Index)", "%.0f B / %.0f B", res.RawBytesPerRow, res.AggBytesPerRow)
	rep.log(t)
	capResults = append(capResults, res)
	if res.SessionsDropped != 0 || hub.SessionCount() != n {
		t.Fatalf("Sitzungen verloren: %d Abbrüche, aktiv %d", res.SessionsDropped, hub.SessionCount())
	}
	if res.InsertErrors != 0 {
		t.Fatalf("%d Schreibfehler", res.InsertErrors)
	}
}

// insertCompact schreibt je Gerät eine Zeile mit 20 Werten (wie das Gateway nach dem
// Bündeln). Doppelte Meldungen (gleiche Minute) werden ignoriert.
func insertCompact(ctx context.Context, tenant string, ids []string, minute time.Time) error {
	vals := make([]string, len(ids))
	for i := range ids {
		var b strings.Builder
		b.WriteByte('{')
		for s := 0; s < sensors; s++ {
			if s > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.FormatFloat(float64(rand.Float32()*100), 'f', 2, 32))
		}
		b.WriteByte('}')
		vals[i] = b.String()
	}
	return signer.InTx(ctx, appPool, []string{tenant}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO tm.samples_raw (tenant_id, device_id, ts, v)
			SELECT $1::uuid, d, $2::timestamptz, v::real[]
			FROM unnest($3::uuid[], $4::text[]) AS u(d, v)
			ON CONFLICT DO NOTHING`, tenant, minute, ids, vals)
		return err
	})
}

// rollup5m verdichtet ein 5-Minuten-Intervall eines Mandanten (im signierten Kontext,
// RLS gilt). Idempotent über den Primärschlüssel.
func rollup5m(ctx context.Context, tenant string, bucket time.Time) (int64, error) {
	var n int64
	err := signer.InTx(ctx, appPool, []string{tenant}, func(tx pgx.Tx) error {
		ct, err := tx.Exec(ctx, `
			INSERT INTO tm.samples_5m (tenant_id, device_id, bucket, vmin, vmax, vavg, n)
			SELECT tenant_id, device_id, $1::timestamptz,
			       array_agg(mn ORDER BY i), array_agg(mx ORDER BY i), array_agg(av ORDER BY i), max(cnt)
			FROM (
				SELECT r.tenant_id, r.device_id, u.i, min(u.v) AS mn, max(u.v) AS mx, avg(u.v)::real AS av, count(*)::smallint AS cnt
				FROM tm.samples_raw r, unnest(r.v) WITH ORDINALITY AS u(v, i)
				WHERE r.ts >= $1::timestamptz AND r.ts < $1::timestamptz + interval '5 minutes'
				GROUP BY r.tenant_id, r.device_id, u.i
			) s
			GROUP BY tenant_id, device_id
			ON CONFLICT DO NOTHING`, bucket)
		n = ct.RowsAffected()
		return err
	})
	return n, err
}

// rollup1h verdichtet die zwölf 5-Minuten-Werte einer Stunde (Mittelwert gewichtet mit n).
func rollup1h(ctx context.Context, tenant string, hour time.Time) (int64, error) {
	var n int64
	err := signer.InTx(ctx, appPool, []string{tenant}, func(tx pgx.Tx) error {
		ct, err := tx.Exec(ctx, `
			INSERT INTO tm.samples_1h (tenant_id, device_id, bucket, vmin, vmax, vavg, n)
			SELECT tenant_id, device_id, $1::timestamptz,
			       array_agg(mn ORDER BY i), array_agg(mx ORDER BY i), array_agg(av ORDER BY i), max(cnt)
			FROM (
				SELECT f.tenant_id, f.device_id, u.i, min(u.mn) AS mn, max(u.mx) AS mx,
				       (sum(u.av * f.n) / sum(f.n))::real AS av, sum(f.n)::smallint AS cnt
				FROM tm.samples_5m f, unnest(f.vmin, f.vmax, f.vavg) WITH ORDINALITY AS u(mn, mx, av, i)
				WHERE f.bucket >= $1::timestamptz AND f.bucket < $1::timestamptz + interval '1 hour'
				GROUP BY f.tenant_id, f.device_id, u.i
			) s
			GROUP BY tenant_id, device_id
			ON CONFLICT DO NOTHING`, hour)
		n = ct.RowsAffected()
		return err
	})
	return n, err
}

// TestCompactTelemetryIsolation: Mandantentrennung der neuen Tabellen (Rohwerte, 5 min, 1 h).
func TestCompactTelemetryIsolation(t *testing.T) {
	ctx := context.Background()
	createCompactPartitions(t)
	tenants := seedTenants(t, "f1000000", 2)
	a := dev{tenants[0], "f1000000-1111-4000-8000-000000000001"}
	b := dev{tenants[1], "f1000000-1111-4000-8000-000000000002"}
	for _, d := range []dev{a, b} {
		if _, err := suPool.Exec(ctx, `INSERT INTO q.devices VALUES ($1, $2)`, d.tenant, d.id); err != nil {
			t.Fatal(err)
		}
	}
	ts := time.Now().UTC().Truncate(time.Minute)
	ins := map[string]string{
		"tm.samples_raw": `INSERT INTO tm.samples_raw VALUES ($1, $2, $3, '{1,2}')`,
		"tm.samples_5m":  `INSERT INTO tm.samples_5m VALUES ($1, $2, $3, '{1,2}', '{1,2}', '{1,2}', 1)`,
		"tm.samples_1h":  `INSERT INTO tm.samples_1h VALUES ($1, $2, $3, '{1,2}', '{1,2}', '{1,2}', 1)`,
	}
	for tbl, q := range ins {
		t.Run(tbl, func(t *testing.T) {
			exec := func(ctxTenant, rowTenant, device, sql string) error {
				return signer.InTx(ctx, appPool, []string{ctxTenant}, func(tx pgx.Tx) error {
					_, err := tx.Exec(ctx, sql, rowTenant, device, ts)
					return err
				})
			}
			if err := exec(a.tenant, b.tenant, b.id, q); err == nil || !strings.Contains(err.Error(), "row-level security") {
				t.Fatalf("fremder Mandant: RLS-Fehler erwartet, bekommen %v", err)
			}
			if err := exec(a.tenant, a.tenant, b.id, q); err == nil || !strings.Contains(err.Error(), "foreign key") {
				t.Fatalf("fremdes Gerät: FK-Fehler erwartet, bekommen %v", err)
			}
			if err := exec(b.tenant, b.tenant, b.id, q); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := signer.InTx(ctx, appPool, []string{a.tenant}, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT count(*) FROM `+tbl+` WHERE device_id = $1`, b.id).Scan(&n)
			}); err != nil || n != 0 {
				t.Fatalf("Mandant A sieht Zeilen von B: %d, %v", n, err)
			}
			// Die Anwendung darf Messwerte weder ändern noch löschen (nur Partitionen werden entfernt).
			for _, sql := range []string{`UPDATE ` + tbl + ` SET tenant_id = $1 WHERE device_id = $2 AND $3::timestamptz IS NOT NULL`,
				`DELETE FROM ` + tbl + ` WHERE tenant_id = $1 AND device_id = $2 AND $3::timestamptz IS NOT NULL`} {
				if err := exec(b.tenant, b.tenant, b.id, sql); err == nil || !strings.Contains(err.Error(), "permission denied") {
					t.Fatalf("%s: Rechtefehler erwartet, bekommen %v", strings.Fields(sql)[0], err)
				}
			}
		})
	}
}
