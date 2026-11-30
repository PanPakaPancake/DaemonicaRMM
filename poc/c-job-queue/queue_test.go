package poc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/c-job-queue/queue"
)

var bg = context.Background()

func resetQueues(t *testing.T) {
	t.Helper()
	if _, err := suPool.Exec(bg, "TRUNCATE q.job_effects, q.jobs, q.outbox, q.inbox, q.agent_commands"); err != nil {
		t.Fatal(err)
	}
}

// enqueue legt Jobs im Mandantenkontext als App an.
func enqueue(t *testing.T, tenant string, n int, extra string) {
	t.Helper()
	err := signer.InTx(bg, appPool, []string{tenant}, func(tx pgx.Tx) error {
		_, err := tx.Exec(bg, fmt.Sprintf(`INSERT INTO q.jobs (tenant_id, kind, backoff_base %s)
			SELECT $1, 'demo', '10 milliseconds' %s FROM generate_series(1, $2)`, colIf(extra), valIf(extra)), tenant, n)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func colIf(s string) string {
	if s == "" {
		return ""
	}
	return ", max_attempts"
}
func valIf(s string) string {
	if s == "" {
		return ""
	}
	return ", " + s
}

// effectHandler schreibt die Wirkung des Jobs im Mandantenkontext.
func effectHandler(name string) queue.Handler {
	return func(ctx context.Context, tx pgx.Tx, j queue.Job) error {
		_, err := tx.Exec(ctx, "INSERT INTO q.job_effects (tenant_id, job_id, worker) VALUES ($1, $2, $3)", j.TenantID, j.ID, name)
		return err
	}
}

func scalar(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := suPool.QueryRow(bg, q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func newWorker(name string, h queue.Handler) *queue.Worker {
	return &queue.Worker{Name: name, Pool: workerPool, Signer: signer, Lease: 2 * time.Second, Batch: 10, Handler: h}
}

// ---------------------------------------------------------------- Rechte

func TestWorkerHasNoDirectQueueAccess(t *testing.T) {
	for _, q := range []string{
		"SELECT count(*) FROM q.jobs",
		"SELECT count(*) FROM q.outbox",
		"SELECT count(*) FROM q.agent_commands",
		"UPDATE q.jobs SET status = 'succeeded'",
		"SELECT count(*) FROM q.devices",
	} {
		if _, err := workerPool.Exec(bg, q); err == nil {
			t.Errorf("worker must not run %q", q)
		}
	}
}

func TestAppCannotCallQueueFunctions(t *testing.T) {
	for _, q := range []string{
		"SELECT * FROM q.claim_jobs(10, '1 minute')",
		"SELECT q.reap_expired_leases()",
		"SELECT q.expire_commands()",
	} {
		if _, err := appPool.Exec(bg, q); err == nil {
			t.Errorf("app must not run %q", q)
		}
	}
}

// ---------------------------------------------------------------- interne Jobs

func TestJobsProcessedExactlyOnceUnderConcurrency(t *testing.T) {
	resetQueues(t)
	enqueue(t, tenantA, 600, "")
	enqueue(t, tenantB, 600, "")

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		w := newWorker(fmt.Sprintf("w%d", i), effectHandler(fmt.Sprintf("w%d", i)))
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
	if got := scalar(t, "SELECT count(*) FROM q.job_effects"); got != 1200 {
		t.Fatalf("want 1200 effects, got %d", got)
	}
	if dup := scalar(t, "SELECT count(*) FROM (SELECT job_id FROM q.job_effects GROUP BY job_id HAVING count(*) > 1) d"); dup != 0 {
		t.Fatalf("%d jobs executed more than once", dup)
	}
	if open := scalar(t, "SELECT count(*) FROM q.jobs WHERE status <> 'succeeded'"); open != 0 {
		t.Fatalf("%d jobs not succeeded", open)
	}
	// Wirkung liegt im richtigen Mandanten.
	if wrong := scalar(t, "SELECT count(*) FROM q.job_effects e JOIN q.jobs j ON j.id = e.job_id WHERE j.tenant_id <> e.tenant_id"); wrong != 0 {
		t.Fatalf("%d effects in wrong tenant", wrong)
	}
}

func TestCrashedWorkerLeaseIsReapedAndRetried(t *testing.T) {
	resetQueues(t)
	enqueue(t, tenantA, 1, "")
	crashed := newWorker("crashed", nil)
	crashed.Lease = 300 * time.Millisecond
	jobs, err := crashed.Claim(bg) // holt den Job und "stürzt ab"
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v %d", err, len(jobs))
	}
	healthy := newWorker("healthy", effectHandler("healthy"))
	if n, _ := healthy.RunOnce(bg); n != 0 {
		t.Fatalf("job must stay leased, but healthy worker got %d", n)
	}
	time.Sleep(400 * time.Millisecond)
	var reaped int
	if err := workerPool.QueryRow(bg, "SELECT q.reap_expired_leases()").Scan(&reaped); err != nil || reaped != 1 {
		t.Fatalf("reap: %v %d", err, reaped)
	}
	if n, err := healthy.RunOnce(bg); err != nil || n != 1 {
		t.Fatalf("healthy worker: %v %d", err, n)
	}
	if a := scalar(t, "SELECT attempts FROM q.jobs"); a != 2 {
		t.Fatalf("want attempts=2, got %d", a)
	}
	if e := scalar(t, "SELECT count(*) FROM q.job_effects"); e != 1 {
		t.Fatalf("want 1 effect, got %d", e)
	}
}

func TestStaleWorkerCannotCompleteAndItsEffectIsRolledBack(t *testing.T) {
	resetQueues(t)
	enqueue(t, tenantA, 1, "")
	var slowRelease = make(chan struct{})
	slow := newWorker("slow", func(ctx context.Context, tx pgx.Tx, j queue.Job) error {
		if err := effectHandler("slow")(ctx, tx, j); err != nil {
			return err
		}
		<-slowRelease // hängt, bis die Lease übernommen wurde
		return nil
	})
	slow.Lease = 300 * time.Millisecond
	jobs, err := slow.Claim(bg)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	defer func() {
		select {
		case <-slowRelease:
		default:
			close(slowRelease)
		}
	}()
	done := make(chan error)
	go func() { _, err := slow.Process(bg, jobs[0]); done <- err }()

	time.Sleep(400 * time.Millisecond)
	if _, err := workerPool.Exec(bg, "SELECT q.reap_expired_leases()"); err != nil {
		t.Fatal(err)
	}
	fast := newWorker("fast", effectHandler("fast"))
	if n, err := fast.RunOnce(bg); err != nil || n != 1 {
		t.Fatalf("fast worker: %v %d", err, n)
	}
	close(slowRelease)
	if err := <-done; !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale worker must get ErrLeaseLost, got %v", err)
	}
	if e := scalar(t, "SELECT count(*) FROM q.job_effects"); e != 1 {
		t.Fatalf("want exactly 1 committed effect (from fast), got %d", e)
	}
	if w := scalar(t, "SELECT count(*) FROM q.job_effects WHERE worker = 'slow'"); w != 0 {
		t.Fatal("effect of stale worker must be rolled back")
	}
}

func TestRetryWithBackoffThenDeadLetter(t *testing.T) {
	resetQueues(t)
	enqueue(t, tenantA, 1, "3")
	var calls atomic.Int32
	w := newWorker("failing", func(context.Context, pgx.Tx, queue.Job) error {
		calls.Add(1)
		return errors.New("boom")
	})
	var statuses []string
	for len(statuses) < 3 {
		jobs, err := w.Claim(bg)
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) == 0 {
			time.Sleep(10 * time.Millisecond) // Backoff abwarten
			continue
		}
		st, err := w.Process(bg, jobs[0])
		if err != nil {
			t.Fatal(err)
		}
		statuses = append(statuses, st)
	}
	if fmt.Sprint(statuses) != "[pending pending dead]" {
		t.Fatalf("unexpected status sequence %v", statuses)
	}
	if calls.Load() != 3 {
		t.Fatalf("want 3 attempts, got %d", calls.Load())
	}
	var lastErr string
	if err := suPool.QueryRow(bg, "SELECT last_error FROM q.jobs").Scan(&lastErr); err != nil || lastErr != "boom" {
		t.Fatalf("dead letter must keep last error: %q %v", lastErr, err)
	}
	if n, _ := w.RunOnce(bg); n != 0 {
		t.Fatal("dead job must not be claimed again")
	}
}

func TestIdempotentEnqueue(t *testing.T) {
	resetQueues(t)
	for i := 0; i < 3; i++ {
		err := signer.InTx(bg, appPool, []string{tenantA}, func(tx pgx.Tx) error {
			_, err := tx.Exec(bg, `INSERT INTO q.jobs (tenant_id, kind, idempotency_key) VALUES ($1, 'report', 'monthly-2026-11')
				ON CONFLICT (tenant_id, kind, idempotency_key) DO NOTHING`, tenantA)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := scalar(t, "SELECT count(*) FROM q.jobs"); n != 1 {
		t.Fatalf("want 1 job, got %d", n)
	}
}

func TestTenantCannotSeeOrEnqueueForeignJobs(t *testing.T) {
	resetQueues(t)
	enqueue(t, tenantA, 5, "")
	err := signer.InTx(bg, appPool, []string{tenantB}, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(bg, "SELECT count(*) FROM q.jobs").Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("tenant B sees %d jobs of A", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = signer.InTx(bg, appPool, []string{tenantB}, func(tx pgx.Tx) error {
		_, err := tx.Exec(bg, "INSERT INTO q.jobs (tenant_id, kind) VALUES ($1, 'x')", tenantA)
		return err
	})
	if err == nil {
		t.Fatal("tenant B must not enqueue jobs for A")
	}
}

// ---------------------------------------------------------------- Outbox

func TestOutboxIsAtomicAndConsumersDeduplicate(t *testing.T) {
	resetQueues(t)
	// Abgebrochene Fachtransaktion: kein Event.
	_ = signer.InTx(bg, appPool, []string{tenantA}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "INSERT INTO q.outbox (tenant_id, event_type) VALUES ($1, 'device.renamed')", tenantA); err != nil {
			return err
		}
		return errors.New("business rule violated") // Rollback
	})
	// Erfolgreiche Fachtransaktion: ein Event.
	if err := signer.InTx(bg, appPool, []string{tenantA}, func(tx pgx.Tx) error {
		_, err := tx.Exec(bg, "INSERT INTO q.outbox (tenant_id, event_type) VALUES ($1, 'device.enrolled')", tenantA)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := scalar(t, "SELECT count(*) FROM q.outbox"); n != 1 {
		t.Fatalf("want 1 outbox event, got %d", n)
	}

	consume := func(tenant, id string) (bool, error) {
		// Konsument im Mandantenkontext: Inbox-Eintrag + Wirkung in einer Transaktion.
		var fresh bool
		err := signer.InTx(bg, workerPool, []string{tenant}, func(tx pgx.Tx) error {
			tag, err := tx.Exec(bg, "INSERT INTO q.inbox (consumer, tenant_id, event_id) VALUES ('notifier', $1, $2) ON CONFLICT DO NOTHING", tenant, id)
			fresh = tag.RowsAffected() == 1
			return err
		})
		return fresh, err
	}
	claim := func() (tenant, id, token string, ok bool) {
		err := workerPool.QueryRow(bg, "SELECT tenant_id, id, lease_token FROM q.claim_outbox(10, '200 milliseconds')").Scan(&tenant, &id, &token)
		return tenant, id, token, err == nil
	}

	// Publisher 1 liefert aus, stürzt aber vor dem ack ab.
	tn, id, _, ok := claim()
	if !ok {
		t.Fatal("no event claimed")
	}
	if fresh, err := consume(tn, id); err != nil || !fresh {
		t.Fatalf("first delivery: %v %v", fresh, err)
	}
	time.Sleep(250 * time.Millisecond)
	// Publisher 2 liefert dasselbe Event erneut (at-least-once) und bestätigt.
	tn2, id2, tok2, ok := claim()
	if !ok || id2 != id {
		t.Fatal("event must be redelivered after lease expiry")
	}
	if fresh, err := consume(tn2, id2); err != nil || fresh {
		t.Fatalf("redelivery must be deduplicated: fresh=%v err=%v", fresh, err)
	}
	var acked bool
	if err := workerPool.QueryRow(bg, "SELECT q.ack_outbox($1, $2, $3)", tn2, id2, tok2).Scan(&acked); err != nil || !acked {
		t.Fatalf("ack: %v %v", acked, err)
	}
	if _, _, _, ok := claim(); ok {
		t.Fatal("acknowledged event must not be delivered again")
	}
}

// ---------------------------------------------------------------- Agent-Befehle

func addCommand(t *testing.T, tenant, device string, expiresIn, ackTimeout time.Duration) string {
	t.Helper()
	var id string
	err := signer.InTx(bg, appPool, []string{tenant}, func(tx pgx.Tx) error {
		return tx.QueryRow(bg, `INSERT INTO q.agent_commands (tenant_id, device_id, kind, expires_at, ack_timeout)
			VALUES ($1, $2, 'collect_inventory', now() + $3::interval, $4) RETURNING id`,
			tenant, device, fmt.Sprintf("%d milliseconds", expiresIn.Milliseconds()), ackTimeout).Scan(&id)
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func cmdStatus(t *testing.T, id string) string {
	t.Helper()
	var s string
	if err := suPool.QueryRow(bg, "SELECT status::text FROM q.agent_commands WHERE id = $1", id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOfflineAgentNeverReceivesExpiredCommands(t *testing.T) {
	resetQueues(t)
	gw := queue.Gateway{Pool: appPool, Signer: signer}
	expiring := addCommand(t, tenantA, deviceA, 200*time.Millisecond, time.Minute)
	valid := addCommand(t, tenantA, deviceA, time.Hour, time.Minute)
	time.Sleep(300 * time.Millisecond) // Agent ist "offline"
	var n int
	if err := workerPool.QueryRow(bg, "SELECT q.expire_commands()").Scan(&n); err != nil || n != 1 {
		t.Fatalf("expire: %v %d", err, n)
	}
	cmds, err := gw.Fetch(bg, tenantA, deviceA, 10) // Agent kommt online
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 1 || cmds[0].ID != valid {
		t.Fatalf("want only the valid command, got %+v", cmds)
	}
	if s := cmdStatus(t, expiring); s != "expired" {
		t.Fatalf("want expired, got %s", s)
	}
}

func TestLostAckLeadsToRedeliveryButNotDoubleExecution(t *testing.T) {
	resetQueues(t)
	gw := queue.Gateway{Pool: appPool, Signer: signer}
	agent := queue.NewSimAgent()
	id := addCommand(t, tenantA, deviceA, time.Hour, 200*time.Millisecond)

	// 1. Zustellung, Agent führt aus, Verbindung bricht VOR der Rückmeldung ab.
	cmds, err := gw.Fetch(bg, tenantA, deviceA, 10)
	if err != nil || len(cmds) != 1 {
		t.Fatalf("fetch: %v %d", err, len(cmds))
	}
	agent.Handle(cmds[0])

	// 2. Vor Ablauf des ack_timeout keine erneute Zustellung.
	if again, _ := gw.Fetch(bg, tenantA, deviceA, 10); len(again) != 0 {
		t.Fatal("command redelivered before ack timeout")
	}
	time.Sleep(250 * time.Millisecond)

	// 3. Wiederverbindung: erneute Zustellung, Agent erkennt die ID und liefert nur das Ergebnis.
	cmds, err = gw.Fetch(bg, tenantA, deviceA, 10)
	if err != nil || len(cmds) != 1 || cmds[0].ID != id {
		t.Fatalf("expected redelivery: %v %+v", err, cmds)
	}
	res := agent.Handle(cmds[0])
	applied, err := gw.Report(bg, tenantA, deviceA, id, true, res)
	if err != nil || !applied {
		t.Fatalf("report: %v %v", applied, err)
	}
	// 4. Doppelte Rückmeldung ist harmlos.
	if applied, err := gw.Report(bg, tenantA, deviceA, id, true, res); err != nil || applied {
		t.Fatalf("duplicate report must be a no-op: %v %v", applied, err)
	}
	if agent.Executions[id] != 1 {
		t.Fatalf("agent executed command %d times", agent.Executions[id])
	}
	if s := cmdStatus(t, id); s != "succeeded" {
		t.Fatalf("want succeeded, got %s", s)
	}
	if a := scalar(t, "SELECT delivery_attempts FROM q.agent_commands WHERE id = $1", id); a != 2 {
		t.Fatalf("want 2 delivery attempts, got %d", a)
	}
}

func TestDeliveredButUnackedCommandBecomesUnknownOnExpiry(t *testing.T) {
	resetQueues(t)
	gw := queue.Gateway{Pool: appPool, Signer: signer}
	id := addCommand(t, tenantA, deviceA, 300*time.Millisecond, time.Minute)
	if cmds, err := gw.Fetch(bg, tenantA, deviceA, 10); err != nil || len(cmds) != 1 {
		t.Fatal("fetch failed")
	}
	time.Sleep(350 * time.Millisecond)
	if _, err := workerPool.Exec(bg, "SELECT q.expire_commands()"); err != nil {
		t.Fatal(err)
	}
	if s := cmdStatus(t, id); s != "unknown" {
		t.Fatalf("want unknown (executed or not is not known), got %s", s)
	}
	// Ein verspätetes Ergebnis klärt den Status.
	if applied, err := gw.Report(bg, tenantA, deviceA, id, true, json.RawMessage(`{"ok":true}`)); err != nil || !applied {
		t.Fatalf("late report: %v %v", applied, err)
	}
	if s := cmdStatus(t, id); s != "succeeded" {
		t.Fatalf("want succeeded after late report, got %s", s)
	}
}

func TestGatewayCannotFetchForeignTenantCommands(t *testing.T) {
	resetQueues(t)
	gw := queue.Gateway{Pool: appPool, Signer: signer}
	addCommand(t, tenantA, deviceA, time.Hour, time.Minute)
	// Ein Agent von Mandant B (Kontext B) gibt die Geräte-ID von A an.
	cmds, err := gw.Fetch(bg, tenantB, deviceA, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 0 {
		t.Fatalf("tenant B fetched %d commands of tenant A", len(cmds))
	}
	// Auch ein Befehl von B an ein Gerät von A ist unmöglich (Composite FK + RLS).
	err = signer.InTx(bg, appPool, []string{tenantB}, func(tx pgx.Tx) error {
		_, err := tx.Exec(bg, "INSERT INTO q.agent_commands (tenant_id, device_id, kind, expires_at) VALUES ($1, $2, 'x', now() + interval '1 hour')", tenantB, deviceA)
		return err
	})
	if err == nil {
		t.Fatal("command for foreign device must be rejected")
	}
}
