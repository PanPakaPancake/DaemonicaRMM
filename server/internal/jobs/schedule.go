package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
)

// Task ist eine Wartungsaufgabe ohne Mandantenbezug. Sie darf nur
// sys-Funktionen aufrufen (TENANT_CONTEXT.md Abschnitt 5) und muss idempotent
// sein.
type Task func(ctx context.Context, q *coredb.Queries) error

// Aufbewahrung erledigter Einträge (DATA_LIFECYCLE.md).
const (
	KeepSucceeded = 7 * 24 * time.Hour
	KeepDead      = 30 * 24 * time.Hour
)

// MaintenanceTasks sind die Standard-Wartungsaufgaben. Die Namen entsprechen
// den Zeilen in jobs.schedules (Migration 00005).
func MaintenanceTasks(logger *slog.Logger) map[string]Task {
	return map[string]Task{
		"jobs.reap_expired_leases": func(ctx context.Context, q *coredb.Queries) error {
			n, err := q.ReapExpiredJobLeases(ctx)
			if err == nil && n > 0 {
				logger.Warn("jobs_leases_reaped", slog.Int64("count", n))
			}
			return err
		},
		"jobs.purge_finished": func(ctx context.Context, q *coredb.Queries) error {
			n, err := q.PurgeFinishedJobs(ctx, coredb.PurgeFinishedJobsParams{
				SucceededOlderThan: interval(KeepSucceeded), DeadOlderThan: interval(KeepDead),
			})
			if err == nil && n > 0 {
				logger.Info("jobs_purged", slog.Int64("count", n))
			}
			return err
		},
		"iam.purge": func(ctx context.Context, q *coredb.Queries) error {
			n, err := q.PurgeIdentity(ctx, interval(KeepSucceeded))
			if err == nil && n > 0 {
				logger.Info("identity_purged", slog.Int64("count", n))
			}
			return err
		},
		"events.purge": func(ctx context.Context, q *coredb.Queries) error {
			n, err := q.PurgeOutbox(ctx, coredb.PurgeOutboxParams{
				PublishedOlderThan: interval(KeepSucceeded), DeadOlderThan: interval(KeepDead),
			})
			if err == nil && n > 0 {
				logger.Info("events_purged", slog.Int64("count", n))
			}
			return err
		},
	}
}

// Scheduler führt fällige Wartungsaufgaben aus. Bei mehreren Workern läuft
// jede fällige Aufgabe nur bei einem.
type Scheduler struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	tasks  map[string]Task
}

// NewScheduler erzeugt einen Scheduler. pool muss als daemonica_worker verbunden sein.
func NewScheduler(pool *pgxpool.Pool, logger *slog.Logger, tasks map[string]Task) *Scheduler {
	return &Scheduler{pool: pool, logger: logger, tasks: tasks}
}

// RunOnce führt alle fälligen Aufgaben aus und liefert ihre Namen.
func (s *Scheduler) RunOnce(ctx context.Context) ([]string, error) {
	names := make([]string, 0, len(s.tasks))
	for n := range s.tasks {
		names = append(names, n)
	}
	sort.Strings(names)
	q := coredb.New(s.pool)
	due, err := q.ClaimDueSchedules(ctx, names)
	if err != nil {
		return nil, fmt.Errorf("jobs: Wartungsplan: %w", err)
	}
	for _, name := range due {
		if err := s.tasks[name](ctx, q); err != nil {
			s.logger.Error("maintenance_failed", slog.String("task", name), slog.String("error", err.Error()))
		}
	}
	return due, nil
}

// Run prüft alle interval auf fällige Aufgaben, bis ctx endet.
func (s *Scheduler) Run(ctx context.Context, every time.Duration) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("maintenance_claim_failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
