package poc

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

// TestPerfThroughput misst den Durchsatz der Job-Queue. Nur mit POC_PERF=1.
func TestPerfThroughput(t *testing.T) {
	if os.Getenv("POC_PERF") != "1" {
		t.Skip("POC_PERF=1 setzen, um die Messung auszuführen")
	}
	fmt.Printf("\n| Worker | Batch | Jobs | Dauer s | Jobs/s |\n| --- | --- | --- | --- | --- |\n")
	for _, cfg := range []struct{ workers, batch int }{{1, 10}, {10, 10}, {20, 25}} {
		resetQueues(t)
		const jobs = 20000
		enqueue(t, tenantA, jobs/2, "")
		enqueue(t, tenantB, jobs/2, "")
		start := time.Now()
		var wg sync.WaitGroup
		for i := 0; i < cfg.workers; i++ {
			w := newWorker(fmt.Sprintf("p%d", i), effectHandler(fmt.Sprintf("p%d", i)))
			w.Batch = cfg.batch
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					n, err := w.RunOnce(bg)
					if err != nil {
						t.Error(err)
						return
					}
					if n == 0 {
						return
					}
				}
			}()
		}
		wg.Wait()
		d := time.Since(start)
		if got := scalar(t, "SELECT count(*) FROM q.job_effects"); got != jobs {
			t.Fatalf("want %d effects, got %d", jobs, got)
		}
		fmt.Printf("| %d | %d | %d | %.1f | %.0f |\n", cfg.workers, cfg.batch, jobs, d.Seconds(), float64(jobs)/d.Seconds())
	}
}
