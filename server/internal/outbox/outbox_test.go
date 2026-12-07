package outbox_test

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
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/outbox"
)

var bg = context.Background()

const (
	tenantA = "aaaaaaaa-0000-4000-8000-000000000001"
	tenantB = "bbbbbbbb-0000-4000-8000-000000000002"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func setup(t *testing.T) *dbtest.Env {
	t.Helper()
	e := dbtest.New(t)
	e.CreateTenants(t, tenantA, tenantB)
	return e
}

// recorder ist ein Empfänger, dessen Wirkung ein Audit-Eintrag je Event ist.
func recorder(name string, calls *atomic.Int32) outbox.Consumer {
	return outbox.Consumer{Name: name, Handle: func(ctx context.Context, tx pgx.Tx, ev outbox.Event) error {
		calls.Add(1)
		return audit.Append(ctx, tx, audit.Event{
			TenantID: ev.TenantID, ActorType: audit.ActorSystem, Action: "test.consumed",
			TargetType: name, TargetID: ev.ID, Outcome: audit.Success,
		})
	}}
}

func publish(t *testing.T, e *dbtest.Env, tenant string, n int) []string {
	t.Helper()
	var ids []string
	err := e.Signer.InTx(bg, e.App, []string{tenant}, func(tx pgx.Tx) error {
		for i := range n {
			id, err := outbox.Publish(bg, tx, tenant, "tenant.renamed", map[string]any{"n": i})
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

// effects zählt Wirkungen je (Empfänger, Event) über alle Mandanten.
func effects(t *testing.T, e *dbtest.Env) map[string]int {
	t.Helper()
	rows, err := e.Super.Query(bg, `SELECT target_type || '/' || target_id, count(*) FROM audit.events
		WHERE action = 'test.consumed' GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		out[k] = n
	}
	return out
}

func newRelay(t *testing.T, e *dbtest.Env, cs ...outbox.Consumer) *outbox.Relay {
	t.Helper()
	r, err := outbox.NewRelay(e.Worker, e.Signer, quiet, outbox.RelayConfig{Batch: 13, Lease: 30 * time.Second}, cs...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func drain(t *testing.T, r *outbox.Relay) {
	t.Helper()
	for {
		n, err := r.RunOnce(bg)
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

func TestOutboxIsAtomicWithBusinessTransaction(t *testing.T) {
	e := setup(t)
	sentinel := errors.New("Fachfehler")
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		if _, err := outbox.Publish(bg, tx, tenantA, "tenant.renamed", nil); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	var calls atomic.Int32
	r := newRelay(t, e, recorder("test.a", &calls))
	drain(t, r)
	if calls.Load() != 0 {
		t.Fatal("Event einer zurückgerollten Transaktion wurde zugestellt")
	}
}

func TestEachConsumerTakesEffectOnceUnderConcurrentRelays(t *testing.T) {
	e := setup(t)
	ids := append(publish(t, e, tenantA, 80), publish(t, e, tenantB, 80)...)
	var a, b atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			drain(t, newRelay(t, e, recorder("test.a", &a), recorder("test.b", &b)))
		}()
	}
	wg.Wait()
	eff := effects(t, e)
	for _, id := range ids {
		for _, c := range []string{"test.a", "test.b"} {
			if eff[c+"/"+id] != 1 {
				t.Fatalf("%s/%s: %d Wirkungen", c, id, eff[c+"/"+id])
			}
		}
	}
	var open int
	if err := e.Super.QueryRow(bg, "SELECT count(*) FROM events.outbox WHERE published_at IS NULL").Scan(&open); err != nil || open != 0 {
		t.Fatalf("%d Events nicht bestätigt (%v)", open, err)
	}
}

// Relay stürzt nach der Wirkung, aber vor der Bestätigung ab: erneute
// Zustellung nach Ablauf der Lease, die Inbox verhindert die doppelte Wirkung.
func TestRedeliveryAfterCrashIsDeduplicated(t *testing.T) {
	e := setup(t)
	id := publish(t, e, tenantA, 1)[0]
	var calls atomic.Int32
	cons := recorder("test.a", &calls)

	// „Abgestürzter“ Relay: holt ab, verarbeitet, bestätigt nie.
	var n int
	if err := e.Worker.QueryRow(bg, "SELECT count(*) FROM sys.claim_outbox(10, interval '1 second')").Scan(&n); err != nil || n != 1 {
		t.Fatalf("claim: %d %v", n, err)
	}
	err := e.Signer.InTx(bg, e.Worker, []string{tenantA}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(bg, "INSERT INTO events.inbox (tenant_id, consumer, event_id) VALUES ($1, 'test.a', $2)", tenantA, id); err != nil {
			return err
		}
		return cons.Handle(bg, tx, outbox.Event{TenantID: tenantA, ID: id, Type: "tenant.renamed"})
	})
	if err != nil {
		t.Fatal(err)
	}
	r := newRelay(t, e, cons)
	if got, _ := r.RunOnce(bg); got != 0 {
		t.Fatal("Event vor Ablauf der Lease erneut abgeholt")
	}
	time.Sleep(1100 * time.Millisecond)
	drain(t, r)
	if calls.Load() != 1 {
		t.Fatalf("Empfänger %d-mal aufgerufen", calls.Load())
	}
	if eff := effects(t, e); eff["test.a/"+id] != 1 {
		t.Fatalf("%d Wirkungen", eff["test.a/"+id])
	}
	var attempts int
	var published bool
	if err := e.Super.QueryRow(bg, "SELECT attempts, published_at IS NOT NULL FROM events.outbox WHERE id = $1", id).Scan(&attempts, &published); err != nil || attempts != 2 || !published {
		t.Fatalf("attempts=%d published=%v err=%v", attempts, published, err)
	}
}

func TestFailingConsumerIsRetriedWithoutRepeatingOthers(t *testing.T) {
	e := setup(t)
	id := publish(t, e, tenantA, 1)[0]
	var good atomic.Int32
	var badCalls atomic.Int32
	bad := outbox.Consumer{Name: "test.bad", Handle: func(context.Context, pgx.Tx, outbox.Event) error {
		if badCalls.Add(1) == 1 {
			return fmt.Errorf("Ziel nicht erreichbar")
		}
		return nil
	}}
	r := newRelay(t, e, recorder("test.good", &good), bad)
	drain(t, r)
	var lastErr string
	var delayed bool
	if err := e.Super.QueryRow(bg, "SELECT last_error, available_at > now() FROM events.outbox WHERE id = $1", id).Scan(&lastErr, &delayed); err != nil {
		t.Fatal(err)
	}
	if lastErr != "test.bad: Ziel nicht erreichbar" || !delayed {
		t.Fatalf("last_error=%q verzögert=%v", lastErr, delayed)
	}
	if _, err := e.Super.Exec(bg, "UPDATE events.outbox SET available_at = now() WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	drain(t, r)
	if good.Load() != 1 || badCalls.Load() != 2 {
		t.Fatalf("good=%d bad=%d", good.Load(), badCalls.Load())
	}
}

func TestConsumerTypeFilter(t *testing.T) {
	e := setup(t)
	publish(t, e, tenantA, 2)
	var calls atomic.Int32
	c := recorder("test.only_other", &calls)
	c.Types = []string{"device.created"}
	drain(t, newRelay(t, e, c))
	if calls.Load() != 0 {
		t.Fatal("Empfänger bekam fremde Event-Typen")
	}
}

func TestOutboxRolesAndTenantIsolation(t *testing.T) {
	e := setup(t)
	id := publish(t, e, tenantB, 1)[0]
	app := func(q string) error {
		return e.Signer.InTx(bg, e.App, []string{tenantB}, func(tx pgx.Tx) error { _, err := tx.Exec(bg, q); return err })
	}
	worker := func(q string) error {
		return e.Signer.InTx(bg, e.Worker, []string{tenantB}, func(tx pgx.Tx) error { _, err := tx.Exec(bg, q); return err })
	}
	for name, c := range map[string]struct {
		run func(string) error
		sql string
	}{
		"App liest Nutzdaten":         {app, "SELECT payload FROM events.outbox"},
		"App holt Events ab":          {app, "SELECT * FROM sys.claim_outbox(10, interval '1 minute')"},
		"App markiert veröffentlicht": {app, "UPDATE events.outbox SET published_at = now()"},
		"Worker markiert direkt":      {worker, "UPDATE events.outbox SET published_at = now()"},
		"Worker löscht Events":        {worker, "DELETE FROM events.outbox"},
		"App schreibt Inbox":          {app, "INSERT INTO events.inbox (tenant_id, consumer, event_id) VALUES ('" + tenantB + "', 'x', '" + id + "')"},
	} {
		if err := c.run(c.sql); pgCode(err) != "42501" {
			t.Errorf("%s: Zugriff verweigert erwartet, bekam %v", name, err)
		}
	}
	err := e.Signer.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
		_, err := outbox.Publish(bg, tx, tenantB, "tenant.renamed", nil)
		return err
	})
	if pgCode(err) != "42501" {
		t.Fatalf("Event für fremden Mandanten: RLS-Verletzung erwartet, bekam %v", err)
	}
	for name, run := range map[string]func(fn func(pgx.Tx) error) error{
		"Worker ohne Kontext":  func(fn func(pgx.Tx) error) error { return pgx.BeginFunc(bg, e.Worker, fn) },
		"Worker mit Kontext A": func(fn func(pgx.Tx) error) error { return e.Signer.InTx(bg, e.Worker, []string{tenantA}, fn) },
	} {
		err := run(func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(bg, "SELECT count(*) FROM events.outbox").Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				return fmt.Errorf("%d fremde Events sichtbar", n)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestPublishValidation(t *testing.T) {
	for name, tc := range map[string]struct {
		typ     string
		payload any
	}{
		"Typ ohne Modul":    {"renamed", nil},
		"Typ mit Leerz.":    {"tenant. renamed", nil},
		"Nutzdaten Liste":   {"tenant.renamed", []int{1}},
		"Nutzdaten zu groß": {"tenant.renamed", map[string]string{"x": string(make([]byte, outbox.MaxPayloadBytes))}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := outbox.Publish(bg, nil, tenantA, tc.typ, tc.payload); !errors.Is(err, outbox.ErrInvalid) {
				t.Fatalf("ErrInvalid erwartet, bekam %v", err)
			}
		})
	}
	if _, err := outbox.NewRelay(nil, nil, quiet, outbox.RelayConfig{},
		outbox.Consumer{Name: "a.b", Handle: func(context.Context, pgx.Tx, outbox.Event) error { return nil }},
		outbox.Consumer{Name: "a.b", Handle: func(context.Context, pgx.Tx, outbox.Event) error { return nil }}); err == nil {
		t.Fatal("doppelter Empfängername akzeptiert")
	}
}
