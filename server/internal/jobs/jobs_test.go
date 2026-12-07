package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/audit"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/jobs"
)

var bg = context.Background()

const (
	tenantA = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB = "bbbbbbbb-0000-4000-8000-000000000002"
	kind    = "test.effect"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func setup(t *testing.T) *dbtest.Env {
	t.Helper()
	e := dbtest.New(t)
	e.CreateTenants(t, tenantA, tenantB)
	return e
}

// effect ist die Datenbankwirkung eines Jobs: ein Audit-Eintrag mit der Job-ID.
func effect(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	return audit.Append(ctx, tx, audit.Event{
		TenantID: j.TenantID, ActorType: audit.ActorSystem, Action: "test.job_effect",
		TargetType: "job", TargetID: j.ID, Outcome: audit.Success,
	})
}

func enqueue(t *testing.T, e *dbtest.Env, tenant string, n int, j jobs.NewJob) []string {
	t.Helper()
	var ids []string
	err := e.Signer.InTx(bg, e.App, []string{tenant}, func(tx pgx.Tx) error {
		for range n {
			id, _, err := jobs.Enqueue(bg, tx, tenant, j)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// effectsPerJob zählt Wirkungen je Job (Superuser-Sicht über alle Mandanten).
func effectsPerJob(t *testing.T, e *dbtest.Env) map[string]int {
	t.Helper()
	rows, err := e.Super.Query(bg, `SELECT a.target_id, count(*) FROM audit.events a
		JOIN jobs.jobs j ON j.tenant_id = a.tenant_id AND j.id::text = a.target_id
		WHERE a.action = 'test.job_effect' GROUP BY a.target_id`)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		out[id] = n
	}
	return out
}

type jobState struct {
	Status    string
	Attempts  int
	LastError *string
}

func state(t *testing.T, e *dbtest.Env, id string) jobState {
	t.Helper()
	var s jobState
	if err := e.Super.QueryRow(bg, "SELECT status::text, attempts, last_error FROM jobs.jobs WHERE id = $1", id).Scan(&s.Status, &s.Attempts, &s.LastError); err != nil {
		t.Fatal(err)
	}
	return s
}

func drain(t *testing.T, w *jobs.Worker) {
	t.Helper()
	for {
		n, err := w.RunOnce(bg)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestJobsRunExactlyOnceUnderConcurrency(t *testing.T) {
	e := setup(t)
	ids := append(enqueue(t, e, tenantA, 150, jobs.NewJob{Kind: kind}), enqueue(t, e, tenantB, 150, jobs.NewJob{Kind: kind})...)

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{Batch: 7, Concurrency: 2, Lease: 30 * time.Second})
			w.Register(kind, effect)
			drain(t, w)
		}()
	}
	wg.Wait()

	eff := effectsPerJob(t, e)
	for _, id := range ids {
		if eff[id] != 1 {
			t.Fatalf("Job %s: %d Wirkungen", id, eff[id])
		}
		if s := state(t, e, id); s.Status != "succeeded" || s.Attempts != 1 {
			t.Fatalf("Job %s: %+v", id, s)
		}
	}
	// Jede Wirkung liegt beim Mandanten des Jobs.
	var wrong int
	if err := e.Super.QueryRow(bg, `SELECT count(*) FROM audit.events a JOIN jobs.jobs j ON j.id::text = a.target_id
		WHERE a.action = 'test.job_effect' AND a.tenant_id <> j.tenant_id`).Scan(&wrong); err != nil || wrong != 0 {
		t.Fatalf("Wirkungen beim falschen Mandanten: %d (%v)", wrong, err)
	}
}

func TestIdempotentEnqueue(t *testing.T) {
	e := setup(t)
	var first string
	for i := range 3 {
		err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			id, created, err := jobs.Enqueue(bg, tx, tenantA, jobs.NewJob{Kind: kind, IdempotencyKey: "einmalig"})
			if err != nil {
				return err
			}
			if i == 0 {
				first = id
			}
			if created != (i == 0) || id != first {
				return fmt.Errorf("Durchlauf %d: id=%s created=%v", i, id, created)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Gleicher Schlüssel bei einem anderen Mandanten ist ein eigener Job.
	other := enqueue(t, e, tenantB, 1, jobs.NewJob{Kind: kind, IdempotencyKey: "einmalig"})
	if other[0] == first {
		t.Fatal("Idempotenzschlüssel wirkt mandantenübergreifend")
	}
}

func TestCrashedWorkerLeaseIsReapedAndJobRetried(t *testing.T) {
	e := setup(t)
	id := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: kind})[0]
	// Ein Worker holt den Job und stürzt ab (schließt nie ab).
	var n int
	if err := e.Worker.QueryRow(bg, "SELECT count(*) FROM sys.claim_jobs(ARRAY['test.effect'], 10, interval '1 second')").Scan(&n); err != nil || n != 1 {
		t.Fatalf("claim: n=%d err=%v", n, err)
	}
	sched := jobs.NewScheduler(e.Worker, quiet, jobs.MaintenanceTasks(quiet))
	// Vor Ablauf der Lease wird nichts zurückgegeben.
	var reaped int64
	if err := e.Worker.QueryRow(bg, "SELECT sys.reap_expired_job_leases()").Scan(&reaped); err != nil || reaped != 0 {
		t.Fatalf("zu früh zurückgegeben: %d %v", reaped, err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := e.Super.Exec(bg, "UPDATE jobs.schedules SET next_run_at = now()"); err != nil {
		t.Fatal(err)
	}
	if _, err := sched.RunOnce(bg); err != nil {
		t.Fatal(err)
	}
	if s := state(t, e, id); s.Status != "pending" || s.LastError == nil || *s.LastError != "lease expired" {
		t.Fatalf("nach Reaper: %+v", s)
	}
	w := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{})
	w.Register(kind, effect)
	drain(t, w)
	if s := state(t, e, id); s.Status != "succeeded" || s.Attempts != 2 {
		t.Fatalf("%+v", s)
	}
	if eff := effectsPerJob(t, e); eff[id] != 1 {
		t.Fatalf("%d Wirkungen", eff[id])
	}
}

// Ein hängender Worker verliert die Lease; seine Wirkung wird zurückgerollt,
// nur die des neuen Workers zählt (Fencing).
func TestStaleWorkerCannotCompleteAndItsEffectIsRolledBack(t *testing.T) {
	e := setup(t)
	id := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: kind})[0]

	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	stale := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{Lease: 3 * time.Second})
	stale.Register(kind, func(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
		calls.Add(1)
		close(started)
		<-release // hängt; danach versucht er seine Wirkung trotzdem
		// (Hinweis: Die Wirkung erst nach dem Hängen schreiben. Ein offener
		// Audit-Eintrag hielte die Sperre auf den Kettenkopf des Mandanten.)
		return effect(context.WithoutCancel(ctx), tx, j)
	})
	done := make(chan struct{})
	go func() { defer close(done); _, _ = stale.RunOnce(bg) }()
	<-started

	// Lease läuft ab (simuliert), Reaper gibt den Job frei, ein anderer Worker erledigt ihn.
	if _, err := e.Super.Exec(bg, "UPDATE jobs.jobs SET lease_until = now() - interval '1 second' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Worker.Exec(bg, "SELECT sys.reap_expired_job_leases()"); err != nil {
		t.Fatal(err)
	}
	fresh := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{})
	fresh.Register(kind, effect)
	drain(t, fresh)

	close(release)
	<-done
	if s := state(t, e, id); s.Status != "succeeded" || s.Attempts != 2 {
		t.Fatalf("%+v", s)
	}
	if eff := effectsPerJob(t, e); eff[id] != 1 {
		t.Fatalf("%d Wirkungen (veralteter Worker wurde wirksam)", eff[id])
	}
	if calls.Load() != 1 {
		t.Fatalf("veralteter Handler %d-mal aufgerufen", calls.Load())
	}
}

func TestHeartbeatKeepsLongJobLeased(t *testing.T) {
	e := setup(t)
	id := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: kind})[0]
	w := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{Lease: 1500 * time.Millisecond})
	w.Register(kind, func(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
		// Läuft länger als die Lease; der Reaper darf den Job nicht freigeben.
		for range 4 {
			time.Sleep(time.Second)
			var reaped int64
			if err := e.Worker.QueryRow(ctx, "SELECT sys.reap_expired_job_leases()").Scan(&reaped); err != nil {
				return err
			}
			if reaped != 0 {
				return jobs.Permanent(fmt.Errorf("Lease trotz Heartbeat abgelaufen"))
			}
		}
		return effect(ctx, tx, j)
	})
	drain(t, w)
	if s := state(t, e, id); s.Status != "succeeded" || s.Attempts != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestRetryWithBackoffThenDeadLetter(t *testing.T) {
	e := setup(t)
	id := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: kind, MaxAttempts: 2})[0]
	w := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{})
	w.Register(kind, func(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
		if err := effect(ctx, tx, j); err != nil {
			return err
		}
		return fmt.Errorf("Versuch %d fehlgeschlagen", j.Attempt)
	})
	drain(t, w)
	s := state(t, e, id)
	if s.Status != "pending" || s.Attempts != 1 || s.LastError == nil || *s.LastError != "Versuch 1 fehlgeschlagen" {
		t.Fatalf("nach Versuch 1: %+v", s)
	}
	var delayed bool
	if err := e.Super.QueryRow(bg, "SELECT run_at > now() FROM jobs.jobs WHERE id = $1", id).Scan(&delayed); err != nil || !delayed {
		t.Fatalf("kein Backoff: %v %v", delayed, err)
	}
	if n, _ := w.RunOnce(bg); n != 0 {
		t.Fatal("Job vor Ablauf des Backoffs erneut abgeholt")
	}
	if _, err := e.Super.Exec(bg, "UPDATE jobs.jobs SET run_at = now() WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if s := state(t, e, id); s.Status != "dead" || s.Attempts != 2 {
		t.Fatalf("nach Versuch 2: %+v", s)
	}
	if eff := effectsPerJob(t, e); eff[id] != 0 {
		t.Fatalf("Wirkung fehlgeschlagener Versuche wurde festgeschrieben: %d", eff[id])
	}
}

func TestPermanentErrorAndPanicAreHandled(t *testing.T) {
	e := setup(t)
	perm := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: "test.permanent"})[0]
	pan := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: "test.panic", MaxAttempts: 1})[0]
	w := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{})
	w.Register("test.permanent", func(context.Context, pgx.Tx, jobs.Job) error {
		return jobs.Permanent(errors.New("ungültige Eingabe"))
	})
	w.Register("test.panic", func(context.Context, pgx.Tx, jobs.Job) error { panic("kaputt") })
	drain(t, w)
	if s := state(t, e, perm); s.Status != "dead" || s.Attempts != 1 {
		t.Fatalf("permanent: %+v", s)
	}
	if s := state(t, e, pan); s.Status != "dead" || s.LastError == nil || *s.LastError != "handler panic: kaputt" {
		t.Fatalf("panic: %+v", s)
	}
}

func TestJobsAreTenantIsolated(t *testing.T) {
	e := setup(t)
	enqueue(t, e, tenantB, 2, jobs.NewJob{Kind: kind, Payload: map[string]any{"geheim": "B"}})
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		_, _, err := jobs.Enqueue(bg, tx, tenantB, jobs.NewJob{Kind: kind})
		return err
	})
	if pgCode(err) != "42501" {
		t.Fatalf("Job für fremden Mandanten: RLS-Verletzung erwartet, bekam %v", err)
	}
	for name, pool := range map[string]func(fn func(pgx.Tx) error) error{
		"App mit Kontext A":    func(fn func(pgx.Tx) error) error { return e.Signer.InTx(bg, e.App, []string{tenantA}, fn) },
		"Worker ohne Kontext":  func(fn func(pgx.Tx) error) error { return pgx.BeginFunc(bg, e.Worker, fn) },
		"Worker mit Kontext A": func(fn func(pgx.Tx) error) error { return e.Signer.InTx(bg, e.Worker, []string{tenantA}, fn) },
	} {
		err := pool(func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(bg, "SELECT count(*) FROM jobs.jobs").Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				return fmt.Errorf("%d fremde Jobs sichtbar", n)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestRolesCannotBypassQueueFunctions(t *testing.T) {
	e := setup(t)
	id := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: kind})[0]
	denied := map[string]struct {
		run func(string) error
		sql string
	}{}
	app := func(q string) error {
		return e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error { _, err := tx.Exec(bg, q); return err })
	}
	worker := func(q string) error {
		return e.Signer.InTx(bg, e.Worker, []string{tenantA}, func(tx pgx.Tx) error { _, err := tx.Exec(bg, q); return err })
	}
	denied["App holt Jobs ab"] = struct {
		run func(string) error
		sql string
	}{app, "SELECT * FROM sys.claim_jobs(ARRAY['test.effect'], 1, interval '1 minute')"}
	denied["App schließt Job ab"] = struct {
		run func(string) error
		sql string
	}{app, "SELECT sys.complete_job('" + tenantA + "', '" + id + "', gen_random_uuid())"}
	denied["App ändert Jobstatus"] = struct {
		run func(string) error
		sql string
	}{app, "UPDATE jobs.jobs SET status = 'succeeded'"}
	denied["Worker ändert Jobstatus"] = struct {
		run func(string) error
		sql string
	}{worker, "UPDATE jobs.jobs SET status = 'succeeded'"}
	denied["Worker löscht Jobs"] = struct {
		run func(string) error
		sql string
	}{worker, "DELETE FROM jobs.jobs"}
	denied["Worker ändert Wartungsplan"] = struct {
		run func(string) error
		sql string
	}{worker, "UPDATE jobs.schedules SET every = interval '10 seconds'"}
	denied["App liest Wartungsplan"] = struct {
		run func(string) error
		sql string
	}{app, "SELECT * FROM jobs.schedules"}
	denied["Worker nimmt Systemrolle an"] = struct {
		run func(string) error
		sql string
	}{worker, "SET ROLE daemonica_system"}
	for name, c := range denied {
		if err := c.run(c.sql); pgCode(err) != "42501" {
			t.Errorf("%s: Zugriff verweigert erwartet, bekam %v", name, err)
		}
	}
	// Ungültige Argumente werden abgewiesen.
	for _, q := range []string{
		"SELECT * FROM sys.claim_jobs(ARRAY['test.effect'], 0, interval '1 minute')",
		"SELECT * FROM sys.claim_jobs(ARRAY['test.effect'], 10, interval '2 hours')",
		"SELECT sys.purge_finished_jobs(interval '1 minute', interval '30 days')",
	} {
		if _, err := e.Worker.Exec(bg, q); pgCode(err) != "22023" {
			t.Errorf("%s: invalid_parameter_value erwartet, bekam %v", q, err)
		}
	}
}

func TestSchedulerRunsEachDueTaskOnce(t *testing.T) {
	e := setup(t)
	var runs atomic.Int32
	tasks := map[string]jobs.Task{}
	for name, task := range jobs.MaintenanceTasks(quiet) {
		tasks[name] = func(ctx context.Context, q *coredb.Queries) error { runs.Add(1); return task(ctx, q) }
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := jobs.NewScheduler(e.Worker, quiet, tasks).RunOnce(bg); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if want := int32(len(tasks)); runs.Load() != want {
		t.Fatalf("erwartet %d Läufe (je Aufgabe einer), bekam %d", want, runs.Load())
	}
	due, err := jobs.NewScheduler(e.Worker, quiet, tasks).RunOnce(bg)
	if err != nil || len(due) != 0 {
		t.Fatalf("sofort erneut fällig: %v %v", due, err)
	}
}

func TestPurgeRemovesOnlyOldFinishedJobs(t *testing.T) {
	e := setup(t)
	ids := enqueue(t, e, tenantA, 3, jobs.NewJob{Kind: kind})
	w := jobs.NewWorker(e.Worker, e.Signer, quiet, jobs.WorkerConfig{})
	w.Register(kind, effect)
	drain(t, w)
	pending := enqueue(t, e, tenantA, 1, jobs.NewJob{Kind: "test.other"})[0]
	// Zwei erledigte Jobs sind älter als die Aufbewahrung.
	if _, err := e.Super.Exec(bg, "UPDATE jobs.jobs SET finished_at = now() - interval '8 days' WHERE id = ANY($1::uuid[])", ids[:2]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Super.Exec(bg, "UPDATE jobs.schedules SET next_run_at = now()"); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.NewScheduler(e.Worker, quiet, jobs.MaintenanceTasks(quiet)).RunOnce(bg); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, _ := e.Super.Query(bg, "SELECT id::text FROM jobs.jobs ORDER BY id")
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{ids[2]: true, pending: true}
	if len(left) != 2 || !want[left[0]] || !want[left[1]] {
		t.Fatalf("verbleibend: %v", left)
	}
}

func TestEnqueueValidation(t *testing.T) {
	cases := map[string]jobs.NewJob{
		"Art ohne Modul":      {Kind: "effect"},
		"Priorität zu groß":   {Kind: kind, Priority: 1001},
		"zu viele Versuche":   {Kind: kind, MaxAttempts: 101},
		"Nutzdaten kein Obj.": {Kind: kind, Payload: []int{1}},
	}
	for name, j := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := jobs.Enqueue(bg, nil, tenantA, j); !errors.Is(err, jobs.ErrInvalid) {
				t.Fatalf("ErrInvalid erwartet, bekam %v", err)
			}
		})
	}
}
