package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/pgid"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

// WorkerConfig steuert einen Worker. Nullwerte bedeuten Standardwerte.
type WorkerConfig struct {
	Lease        time.Duration // Standard 60 s; Heartbeat alle Lease/3
	Batch        int           // Jobs je Abholung, Standard 10
	Concurrency  int           // parallele Jobs, Standard 4
	PollInterval time.Duration // Pause, wenn nichts zu tun ist, Standard 1 s
}

func (c *WorkerConfig) defaults() {
	if c.Lease <= 0 {
		c.Lease = 60 * time.Second
	}
	if c.Batch <= 0 {
		c.Batch = 10
	}
	if c.Concurrency <= 0 {
		c.Concurrency = 4
	}
	if c.PollInterval <= 0 {
		c.PollInterval = time.Second
	}
}

// Worker holt Jobs ab und führt sie aus. pool muss als daemonica_worker
// verbunden sein.
type Worker struct {
	pool     *pgxpool.Pool
	signer   *tenantctx.Signer
	logger   *slog.Logger
	cfg      WorkerConfig
	handlers map[string]Handler
}

// NewWorker erzeugt einen Worker ohne Handler.
func NewWorker(pool *pgxpool.Pool, signer *tenantctx.Signer, logger *slog.Logger, cfg WorkerConfig) *Worker {
	cfg.defaults()
	return &Worker{pool: pool, signer: signer, logger: logger, cfg: cfg, handlers: map[string]Handler{}}
}

// Register meldet einen Handler für eine Job-Art an. Nur angemeldete Arten
// werden abgeholt.
func (w *Worker) Register(kind string, h Handler) {
	if !kindRe.MatchString(kind) {
		panic(fmt.Sprintf("jobs: ungültige Job-Art %q", kind))
	}
	w.handlers[kind] = h
}

func (w *Worker) kinds() []string {
	out := make([]string, 0, len(w.handlers))
	for k := range w.handlers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Run arbeitet, bis ctx endet.
func (w *Worker) Run(ctx context.Context) error {
	if len(w.handlers) == 0 {
		<-ctx.Done()
		return nil
	}
	for {
		n, err := w.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			w.logger.Error("jobs_claim_failed", slog.String("error", err.Error()))
		}
		if n > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(w.cfg.PollInterval):
		}
	}
}

// RunOnce holt einmal bis zu Batch Jobs ab und führt sie aus. Liefert die
// Zahl abgeholter Jobs.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	if len(w.handlers) == 0 {
		return 0, nil
	}
	claimed, err := coredb.New(w.pool).ClaimJobs(ctx, coredb.ClaimJobsParams{
		Kinds: w.kinds(), MaxRows: int32(w.cfg.Batch), Lease: interval(w.cfg.Lease), // #nosec G115 -- Batch ist klein
	})
	if err != nil {
		return 0, fmt.Errorf("jobs: abholen: %w", err)
	}
	sem := make(chan struct{}, w.cfg.Concurrency)
	var wg sync.WaitGroup
	for _, c := range claimed {
		sem <- struct{}{}
		wg.Add(1)
		go func(c coredb.ClaimJobsRow) {
			defer func() { <-sem; wg.Done() }()
			w.process(ctx, c)
		}(c)
	}
	wg.Wait()
	return len(claimed), nil
}

var errLeaseLost = errors.New("jobs: Lease verloren")

func (w *Worker) process(ctx context.Context, c coredb.ClaimJobsRow) {
	tenant, id := pgid.String(c.TenantID), pgid.String(c.ID)
	log := w.logger.With(slog.String("job_id", id), slog.String("tenant_id", tenant), slog.String("kind", c.Kind), slog.Int("attempt", int(c.Attempts)))
	h := w.handlers[c.Kind]

	// Heartbeat: Lease regelmäßig verlängern. Geht sie verloren, wird der
	// Handler abgebrochen; sein Abschluss würde ohnehin abgewiesen.
	hctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		t := time.NewTicker(w.cfg.Lease / 3)
		defer t.Stop()
		for {
			select {
			case <-hctx.Done():
				return
			case <-t.C:
				ok, err := coredb.New(w.pool).ExtendJobLease(hctx, coredb.ExtendJobLeaseParams{
					PTenant: c.TenantID, PID: c.ID, PToken: c.LeaseToken, Lease: interval(w.cfg.Lease),
				})
				if err == nil && !ok {
					log.Warn("job_lease_lost")
					cancel()
					return
				}
			}
		}
	}()

	err := w.signer.InTx(hctx, w.pool, []string{tenant}, func(tx pgx.Tx) error {
		q := coredb.New(tx)
		row, err := q.GetJob(hctx, coredb.GetJobParams{TenantID: c.TenantID, ID: c.ID})
		if err != nil {
			return fmt.Errorf("job lesen: %w", err)
		}
		if err := runHandler(hctx, h, tx, Job{TenantID: tenant, ID: id, Kind: c.Kind, Attempt: c.Attempts, Payload: row.Payload}); err != nil {
			return err
		}
		ok, err := q.CompleteJob(hctx, coredb.CompleteJobParams{PTenant: c.TenantID, PID: c.ID, PToken: c.LeaseToken})
		if err != nil {
			return fmt.Errorf("job abschließen: %w", err)
		}
		if !ok {
			return errLeaseLost
		}
		return nil
	})
	cancel()
	<-hbDone
	if err == nil {
		log.Info("job_succeeded")
		return
	}
	if errors.Is(err, errLeaseLost) {
		log.Warn("job_lease_lost_rolled_back")
		return
	}
	// Fehlschlag außerhalb der (zurückgerollten) Job-Transaktion melden.
	status, ferr := coredb.New(w.pool).FailJob(ctx, coredb.FailJobParams{
		PTenant: c.TenantID, PID: c.ID, PToken: c.LeaseToken, ErrorText: err.Error(), Permanent: IsPermanent(err),
	})
	switch {
	case ferr != nil:
		log.Error("job_fail_report_failed", slog.String("error", ferr.Error()))
	case status == "":
		log.Warn("job_lease_lost")
	default:
		log.Warn("job_failed", slog.String("status", status), slog.String("error", err.Error()))
	}
}

// runHandler fängt Panics im Handler ab und macht daraus einen Fehler.
func runHandler(ctx context.Context, h Handler, tx pgx.Tx, j Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("handler panic: %v", r)
		}
	}()
	return h(ctx, tx, j)
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}
