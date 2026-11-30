package poc

import (
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
)

// TestPerfOverhead misst den Mehraufwand der Policy-Prüfung.
// Nur mit POC_PERF=1, weil es ~1 Mio. Zeilen anlegt.
func TestPerfOverhead(t *testing.T) {
	if os.Getenv("POC_PERF") != "1" {
		t.Skip("POC_PERF=1 setzen, um die Messung auszuführen")
	}
	const tenants, perTenant = 1000, 1000
	for _, schema := range []string{"v1", "v2"} {
		for _, q := range []string{
			fmt.Sprintf(`INSERT INTO %s.tenants SELECT ('00000000-0000-4000-9000-'||lpad(g::text,12,'0'))::uuid, 'perf '||g FROM generate_series(1,%d) g`, schema, tenants),
			fmt.Sprintf(`INSERT INTO %s.devices (tenant_id, hostname) SELECT ('00000000-0000-4000-9000-'||lpad(t::text,12,'0'))::uuid, 'host-'||d FROM generate_series(1,%d) t, generate_series(1,%d) d`, schema, tenants, perTenant),
			fmt.Sprintf("ANALYZE %s.devices", schema),
		} {
			if _, err := suPool.Exec(bg, q); err != nil {
				t.Fatal(err)
			}
		}
	}
	tenant := "00000000-0000-4000-9000-000000000500"

	type variant struct {
		name string
		run  func(fn func(pgx.Tx) error) error
		tbl  string
	}
	variants := []variant{
		{"ohne RLS (Superuser, WHERE tenant_id)", func(fn func(pgx.Tx) error) error { return pgx.BeginFunc(bg, suPool, fn) }, "v2"},
		{"V1 naive Variable", func(fn func(pgx.Tx) error) error { return tenantctx.NaiveInTx(bg, appPool, tenant, fn) }, "v1"},
		{"V2 signierter Kontext", func(fn func(pgx.Tx) error) error { return signer.InTx(bg, appPool, []string{tenant}, fn) }, "v2"},
	}
	queries := []struct{ name, sql string }{
		{"Liste 1.000 Geräte eines Mandanten", "SELECT count(*) FROM %s.devices WHERE tenant_id = '" + tenant + "' AND hostname LIKE 'host-%%'"},
		{"Einzelnes Gerät per Hostname", "SELECT count(*) FROM %s.devices WHERE tenant_id = '" + tenant + "' AND hostname = 'host-777'"},
	}
	const iterations = 500
	fmt.Printf("\n| Abfrage | Variante | Median ms | p95 ms |\n| --- | --- | --- | --- |\n")
	for _, q := range queries {
		for _, v := range variants {
			durs := make([]time.Duration, 0, iterations)
			for i := 0; i < iterations; i++ {
				start := time.Now()
				err := v.run(func(tx pgx.Tx) error {
					var n int
					return tx.QueryRow(bg, fmt.Sprintf(q.sql, v.tbl)).Scan(&n)
				})
				if err != nil {
					t.Fatal(err)
				}
				durs = append(durs, time.Since(start))
			}
			sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
			fmt.Printf("| %s | %s | %.3f | %.3f |\n", q.name, v.name,
				float64(durs[len(durs)/2].Microseconds())/1000, float64(durs[len(durs)*95/100].Microseconds())/1000)
		}
	}

	// Plan prüfen: Policy-Funktion soll als InitPlan einmal pro Abfrage laufen.
	err := signer.InTx(bg, appPool, []string{tenant}, func(tx pgx.Tx) error {
		rows, err := tx.Query(bg, "EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY OFF) SELECT count(*) FROM v2.devices WHERE hostname = 'host-777'")
		if err != nil {
			return err
		}
		defer rows.Close()
		fmt.Println("\nEXPLAIN V2 (ohne tenant_id im WHERE, nur RLS):")
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				return err
			}
			fmt.Println("    " + line)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}
