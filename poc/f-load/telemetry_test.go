package load_test

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// createPartitions legt Tagespartitionen von gestern bis morgen an (als Besitzerrolle).
// Im Produkt übernimmt das ein Wartungsjob im Voraus.
func createPartitions(t *testing.T) {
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
	if _, err := conn.ExecContext(ctx, "SET ROLE daemonica_owner"); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	for d := -1; d <= 1; d++ {
		from := day.AddDate(0, 0, d)
		to := from.AddDate(0, 0, 1)
		q := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS tm.metrics_%s PARTITION OF tm.metrics FOR VALUES FROM ('%s') TO ('%s')`,
			from.Format("20060102"), from.Format(time.RFC3339), to.Format(time.RFC3339))
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.ExecContext(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
}

type batch struct {
	tenant, device string
	ts             []time.Time
	sensor         []int16
	value          []float64
}

func insertBatch(ctx context.Context, b batch) error {
	return signer.InTx(ctx, appPool, []string{b.tenant}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO tm.metrics (tenant_id, device_id, ts, sensor, value)
			SELECT $1, $2, unnest($3::timestamptz[]), unnest($4::int2[]), unnest($5::float8[])`,
			b.tenant, b.device, b.ts, b.sensor, b.value)
		return err
	})
}

// TestTelemetryIngest misst, wie viele Messwerte pro Sekunde in eine partitionierte
// Tabelle mit RLS und Composite-FK geschrieben werden können, und wie viel Platz
// sie belegen. Ein Batch entspricht einer Agent-Meldung.
func TestTelemetryIngest(t *testing.T) {
	devicesN := envInt("POC_LOAD_TM_DEVICES", 1000)
	tenantsN := envInt("POC_LOAD_TENANTS", 20)
	rowsTarget := envInt("POC_LOAD_TM_ROWS", 200000)
	workers := envInt("POC_LOAD_TM_WORKERS", 8)
	ctx := context.Background()
	rep := &report{}

	tenants := seedTenants(t, "e0000000", tenantsN)
	type dev struct{ tenant, id string }
	devs := make([]dev, devicesN)
	for i := range devs {
		devs[i] = dev{tenants[i%tenantsN], fmt.Sprintf("e0000000-1111-4000-8000-%012d", i)}
		if _, err := suPool.Exec(ctx, `INSERT INTO q.devices VALUES ($1, $2)`, devs[i].tenant, devs[i].id); err != nil {
			t.Fatal(err)
		}
	}
	createPartitions(t)

	t.Run("COPY is not available under RLS", func(t *testing.T) {
		err := signer.InTx(ctx, appPool, []string{devs[0].tenant}, func(tx pgx.Tx) error {
			_, err := tx.CopyFrom(ctx, pgx.Identifier{"tm", "metrics"}, []string{"tenant_id", "device_id", "ts", "sensor", "value"},
				pgx.CopyFromRows([][]any{{devs[0].tenant, devs[0].id, time.Now(), int16(1), 1.0}}))
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "row-level security") {
			t.Fatalf("expected COPY to be rejected under RLS, got %v", err)
		}
		rep.add("COPY FROM unter RLS", "abgelehnt (%s)", strings.SplitN(err.Error(), " (SQLSTATE", 2)[0])
	})

	t.Run("cross-tenant insert rejected", func(t *testing.T) {
		a, b := devs[0], devs[1] // verschiedene Mandanten
		one := func(ctxTenant, rowTenant, device string) error {
			return signer.InTx(ctx, appPool, []string{ctxTenant}, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `INSERT INTO tm.metrics VALUES ($1, $2, now(), 1, 1)`, rowTenant, device)
				return err
			})
		}
		// Zeile des fremden Mandanten im eigenen Kontext: RLS (WITH CHECK).
		if err := one(a.tenant, b.tenant, b.id); err == nil || !strings.Contains(err.Error(), "row-level security") {
			t.Fatalf("expected RLS violation, got %v", err)
		}
		// Eigener Mandant, fremdes Gerät: Composite-FK.
		if err := one(a.tenant, a.tenant, b.id); err == nil || !strings.Contains(err.Error(), "foreign key") {
			t.Fatalf("expected FK violation, got %v", err)
		}
	})

	for _, perBatch := range []struct{ sensors, samples int }{{20, 1}, {20, 5}} {
		size := perBatch.sensors * perBatch.samples
		t.Run(fmt.Sprintf("batch of %d rows", size), func(t *testing.T) {
			if _, err := suPool.Exec(ctx, `TRUNCATE tm.metrics`); err != nil {
				t.Fatal(err)
			}
			nBatches := rowsTarget / size
			jobs := make(chan batch, workers*2)
			var errs atomic.Int64
			var wg sync.WaitGroup
			for range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for b := range jobs {
						if insertBatch(ctx, b) != nil {
							errs.Add(1)
						}
					}
				}()
			}
			now := time.Now()
			start := time.Now()
			for i := range nBatches {
				d := devs[i%devicesN]
				b := batch{tenant: d.tenant, device: d.id}
				for s := 0; s < perBatch.sensors; s++ {
					for k := 0; k < perBatch.samples; k++ {
						b.ts = append(b.ts, now.Add(-time.Duration(rand.IntN(3600))*time.Second))
						b.sensor = append(b.sensor, int16(s))
						b.value = append(b.value, rand.Float64()*100)
					}
				}
				jobs <- b
			}
			close(jobs)
			wg.Wait()
			dur := time.Since(start)
			if e := errs.Load(); e != 0 {
				t.Fatalf("%d batches failed", e)
			}
			var rows, bytes int64
			if err := suPool.QueryRow(ctx, `
				SELECT (SELECT count(*) FROM tm.metrics),
				       (SELECT sum(pg_total_relation_size(inhrelid)) FROM pg_inherits WHERE inhparent = 'tm.metrics'::regclass)`).
				Scan(&rows, &bytes); err != nil {
				t.Fatal(err)
			}
			if rows != int64(nBatches*size) {
				t.Fatalf("rows=%d want %d", rows, nBatches*size)
			}
			rep.add(fmt.Sprintf("Batch %d Zeilen, %d parallel: Zeilen/s", size, workers), "%.0f (%.0f Batches/s; %d Zeilen in %s)",
				float64(rows)/dur.Seconds(), float64(nBatches)/dur.Seconds(), rows, dur.Round(time.Millisecond))
			rep.add(fmt.Sprintf("Batch %d Zeilen: Platz je Zeile inkl. Index", size), "%.0f Byte", float64(bytes)/float64(rows))
		})
	}
	rep.log(t)
}
