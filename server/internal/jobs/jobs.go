// Package jobs stellt interne Hintergrundjobs bereit (Phase 1 / M4, ADR-0011).
//
// Jobs sind mandantengebunden und werden in einer Transaktion mit signiertem
// Tenant-Kontext eingestellt (Enqueue) und ausgeführt (Worker). Ein Handler
// bekommt die Transaktion des Jobs: Seine Datenbankwirkung und der Abschluss
// des Jobs werden gemeinsam festgeschrieben. Verliert der Worker die Lease
// (z. B. weil er hing), schlägt der Abschluss fehl und die Wirkung wird
// zurückgerollt (Fencing).
//
// Wirkungen außerhalb der Datenbank (E-Mail, Webhook, Agent) sind höchstens
// „mindestens einmal“: Handler müssen dafür idempotent sein, z. B. mit der
// Job-ID als Idempotenzschlüssel beim Empfänger.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/pgid"
)

var kindRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// ErrInvalid meldet einen ungültigen Job.
var ErrInvalid = errors.New("jobs: ungültiger Job")

// MaxPayloadBytes entspricht der Grenze in der Datenbank.
const MaxPayloadBytes = 65536

// NewJob beschreibt einen einzustellenden Job.
type NewJob struct {
	Kind    string // registrierte Job-Art, z. B. "patch.scan"
	Payload any    // wird als JSON-Objekt gespeichert; keine Geheimnisse
	// Priority: kleinere Werte zuerst (0..1000, Standard 100).
	Priority int16
	// RunAt: frühester Start (Standard: sofort).
	RunAt time.Time
	// MaxAttempts: 1..100 (Standard 5).
	MaxAttempts int32
	// IdempotencyKey: optional; gleicher Schlüssel und gleiche Art legen
	// keinen zweiten Job an.
	IdempotencyKey string
}

// Enqueue stellt einen Job ein. tx muss den Tenant-Kontext von tenantID
// tragen. created ist false, wenn es den Job mit diesem Idempotenzschlüssel
// schon gab; id ist dann die des bestehenden Jobs.
func Enqueue(ctx context.Context, tx pgx.Tx, tenantID string, j NewJob) (id string, created bool, err error) {
	if !kindRe.MatchString(j.Kind) || len(j.Kind) > 100 {
		return "", false, fmt.Errorf("%w: Art %q", ErrInvalid, j.Kind)
	}
	if len(j.IdempotencyKey) > 200 {
		return "", false, fmt.Errorf("%w: Idempotenzschlüssel zu lang", ErrInvalid)
	}
	if j.Priority == 0 {
		j.Priority = 100
	}
	if j.Priority < 0 || j.Priority > 1000 {
		return "", false, fmt.Errorf("%w: Priorität außerhalb 0..1000", ErrInvalid)
	}
	if j.MaxAttempts == 0 {
		j.MaxAttempts = 5
	}
	if j.MaxAttempts < 1 || j.MaxAttempts > 100 {
		return "", false, fmt.Errorf("%w: max_attempts außerhalb 1..100", ErrInvalid)
	}
	payload := []byte("{}")
	if j.Payload != nil {
		payload, err = json.Marshal(j.Payload)
		if err != nil {
			return "", false, fmt.Errorf("%w: Nutzdaten: %v", ErrInvalid, err)
		}
		if len(payload) == 0 || payload[0] != '{' {
			return "", false, fmt.Errorf("%w: Nutzdaten müssen ein JSON-Objekt sein", ErrInvalid)
		}
	}
	if len(payload) > MaxPayloadBytes {
		return "", false, fmt.Errorf("%w: Nutzdaten größer als %d Byte", ErrInvalid, MaxPayloadBytes)
	}
	tenant, err := pgid.Parse(tenantID)
	if err != nil {
		return "", false, fmt.Errorf("%w: tenant_id: %v", ErrInvalid, err)
	}
	runAt := pgtype.Timestamptz{Time: j.RunAt, Valid: !j.RunAt.IsZero()}
	if !runAt.Valid {
		runAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}
	q := coredb.New(tx)
	uid, err := q.EnqueueJob(ctx, coredb.EnqueueJobParams{
		TenantID: tenant, Kind: j.Kind, Payload: payload, Priority: j.Priority,
		RunAt: runAt, MaxAttempts: j.MaxAttempts, IdempotencyKey: pgid.Text(j.IdempotencyKey),
	})
	if errors.Is(err, pgx.ErrNoRows) && j.IdempotencyKey != "" {
		uid, err = q.GetJobByIdempotencyKey(ctx, coredb.GetJobByIdempotencyKeyParams{
			TenantID: tenant, Kind: j.Kind, IdempotencyKey: pgid.Text(j.IdempotencyKey),
		})
		if err != nil {
			return "", false, fmt.Errorf("jobs: bestehenden Job lesen: %w", err)
		}
		return pgid.String(uid), false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("jobs: einstellen: %w", err)
	}
	return pgid.String(uid), true, nil
}

// Job ist ein abgeholter Job, wie ihn ein Handler sieht.
type Job struct {
	TenantID string
	ID       string
	Kind     string
	Attempt  int32 // 1 beim ersten Versuch
	Payload  json.RawMessage
}

// Handler führt einen Job in der Transaktion tx aus (Tenant-Kontext des Jobs
// ist gesetzt). Ein Fehler führt zu einem erneuten Versuch mit Backoff, ein
// mit Permanent markierter Fehler sofort zu „dead“.
type Handler func(ctx context.Context, tx pgx.Tx, job Job) error

type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent markiert einen Fehler als endgültig (kein weiterer Versuch).
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

// IsPermanent meldet, ob err mit Permanent markiert wurde.
func IsPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p)
}
