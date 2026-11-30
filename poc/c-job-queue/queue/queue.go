// Package queue enthält die Go-Seite der PoC-C-Queues: Worker für interne Jobs,
// Outbox-Publisher und Agent-Gateway für Befehle.
//
// PoC-Code, kein Produktcode.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
)

// ErrLeaseLost: Ein anderer Worker hat den Job übernommen. Die Arbeit dieser
// Transaktion wurde zurückgerollt.
var ErrLeaseLost = errors.New("queue: lease lost")

type Job struct {
	TenantID string
	ID       string
	Kind     string
	Attempts int
	Token    string
}

// Handler führt einen Job im Mandantenkontext aus. Alles, was er über tx schreibt,
// wird nur zusammen mit dem Abschluss des Jobs festgeschrieben.
type Handler func(ctx context.Context, tx pgx.Tx, j Job) error

type Worker struct {
	Name    string
	Pool    *pgxpool.Pool // Verbindung als daemonica_worker
	Signer  tenantctx.Signer
	Lease   time.Duration
	Batch   int
	Handler Handler
}

func (w *Worker) Claim(ctx context.Context) ([]Job, error) {
	rows, err := w.Pool.Query(ctx, "SELECT tenant_id, id, kind, attempts, lease_token FROM q.claim_jobs($1, $2)", w.Batch, w.Lease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) {
		var j Job
		err := r.Scan(&j.TenantID, &j.ID, &j.Kind, &j.Attempts, &j.Token)
		return j, err
	})
}

type handlerError struct{ err error }

func (h handlerError) Error() string { return h.err.Error() }

// Process führt einen geholten Job aus. Ergebnis: "succeeded", "pending" (Retry),
// "dead" oder ErrLeaseLost.
func (w *Worker) Process(ctx context.Context, j Job) (string, error) {
	err := w.Signer.InTx(ctx, w.Pool, []string{j.TenantID}, func(tx pgx.Tx) error {
		if err := w.Handler(ctx, tx, j); err != nil {
			return handlerError{err}
		}
		var ok bool
		if err := tx.QueryRow(ctx, "SELECT q.complete_job($1, $2, $3)", j.TenantID, j.ID, j.Token).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrLeaseLost // Rollback: Wirkung des Handlers verfällt.
		}
		return nil
	})
	var he handlerError
	switch {
	case err == nil:
		return "succeeded", nil
	case errors.As(err, &he):
		var st *string
		if err := w.Pool.QueryRow(ctx, "SELECT q.fail_job($1, $2, $3, $4)::text", j.TenantID, j.ID, j.Token, he.Error()).Scan(&st); err != nil {
			return "", err
		}
		if st == nil {
			return "", ErrLeaseLost
		}
		return *st, nil
	default:
		return "", err
	}
}

// RunOnce holt einen Stapel und verarbeitet ihn. Liefert die Anzahl geholter Jobs.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	jobs, err := w.Claim(ctx)
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		if _, err := w.Process(ctx, j); err != nil && !errors.Is(err, ErrLeaseLost) {
			return len(jobs), err
		}
	}
	return len(jobs), nil
}

// ---------------------------------------------------------------- Agent-Befehle

type Command struct {
	ID        string
	Kind      string
	Payload   json.RawMessage
	ExpiresAt time.Time
}

// Gateway steht für den Agent-Gateway-Dienst. Mandant und Gerät stammen aus dem
// verifizierten Gerätezertifikat, nie aus der Nachricht des Agents.
type Gateway struct {
	Pool   *pgxpool.Pool // Verbindung als daemonica_app
	Signer tenantctx.Signer
}

// Fetch stellt fällige Befehle zu. Befehle, deren Bestätigung ausblieb, werden nach
// ack_timeout erneut zugestellt (at-least-once). Abgelaufene Befehle nie.
func (g Gateway) Fetch(ctx context.Context, tenant, device string, limit int) ([]Command, error) {
	var out []Command
	err := g.Signer.InTx(ctx, g.Pool, []string{tenant}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH c AS (
				SELECT tenant_id, id FROM q.agent_commands
				WHERE tenant_id = $1 AND device_id = $2
				  AND not_before <= clock_timestamp() AND expires_at > clock_timestamp()
				  AND (status = 'queued' OR (status = 'delivered' AND redeliver_after < clock_timestamp()))
				ORDER BY priority, created_at
				LIMIT $3
				FOR UPDATE SKIP LOCKED
			)
			UPDATE q.agent_commands a
			   SET status = 'delivered', delivery_attempts = a.delivery_attempts + 1,
			       delivered_at = clock_timestamp(), redeliver_after = clock_timestamp() + a.ack_timeout
			  FROM c WHERE a.tenant_id = c.tenant_id AND a.id = c.id
			RETURNING a.id, a.kind, a.payload, a.expires_at`, tenant, device, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Command, error) {
			var c Command
			err := r.Scan(&c.ID, &c.Kind, &c.Payload, &c.ExpiresAt)
			return c, err
		})
		return err
	})
	return out, err
}

// Report speichert das Ergebnis. Idempotent: eine wiederholte Meldung ändert nichts
// und liefert false. Auch nach Status "unknown" (Ablauf ohne Rückmeldung) wird ein
// verspätetes Ergebnis noch angenommen, weil es den tatsächlichen Zustand klärt.
func (g Gateway) Report(ctx context.Context, tenant, device, cmdID string, success bool, result json.RawMessage) (bool, error) {
	status := "failed"
	if success {
		status = "succeeded"
	}
	var applied bool
	err := g.Signer.InTx(ctx, g.Pool, []string{tenant}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE q.agent_commands SET status = $4::q.cmd_status, result = $5, finished_at = clock_timestamp()
			WHERE tenant_id = $1 AND device_id = $2 AND id = $3 AND status IN ('delivered', 'unknown')`,
			tenant, device, cmdID, status, result)
		applied = tag.RowsAffected() == 1
		return err
	})
	return applied, err
}

// SimAgent simuliert die Agent-Seite: Er merkt sich ausgeführte Befehls-IDs samt
// Ergebnis (im echten Agent: persistent auf Platte) und führt nichts doppelt aus.
type SimAgent struct {
	Executed   map[string]json.RawMessage
	Executions map[string]int
}

func NewSimAgent() *SimAgent {
	return &SimAgent{Executed: map[string]json.RawMessage{}, Executions: map[string]int{}}
}

// Handle liefert das Ergebnis; führt nur aus, wenn die ID neu ist.
func (a *SimAgent) Handle(c Command) json.RawMessage {
	if r, ok := a.Executed[c.ID]; ok {
		return r
	}
	a.Executions[c.ID]++
	r := json.RawMessage(`{"ok":true}`)
	a.Executed[c.ID] = r
	return r
}
