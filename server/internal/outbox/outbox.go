// Package outbox setzt die Transactional Outbox um (Phase 1 / M4, ADR-0011).
//
// Ein Modul ruft Publish in derselben Transaktion auf wie seine fachliche
// Änderung. Der Relay stellt die Events danach mindestens einmal an die
// registrierten Empfänger zu. Jeder Empfänger wird je Event höchstens einmal
// wirksam: Die Inbox-Markierung und seine Wirkung liegen in derselben
// Transaktion (im Tenant-Kontext des Events).
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/pgid"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

var (
	typeRe     = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	consumerRe = regexp.MustCompile(`^[a-z][a-z0-9_.]*$`)
)

// ErrInvalid meldet ein ungültiges Event.
var ErrInvalid = errors.New("outbox: ungültiges Event")

// MaxPayloadBytes entspricht der Grenze in der Datenbank.
const MaxPayloadBytes = 65536

// Publish schreibt ein Event. tx muss den Tenant-Kontext von tenantID tragen.
// payload wird als JSON-Objekt gespeichert und darf keine Geheimnisse enthalten.
func Publish(ctx context.Context, tx pgx.Tx, tenantID, eventType string, payload any) (string, error) {
	if len(eventType) > 100 || !typeRe.MatchString(eventType) {
		return "", fmt.Errorf("%w: Typ %q", ErrInvalid, eventType)
	}
	b := []byte("{}")
	if payload != nil {
		var err error
		if b, err = json.Marshal(payload); err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if len(b) == 0 || b[0] != '{' {
			return "", fmt.Errorf("%w: Nutzdaten müssen ein JSON-Objekt sein", ErrInvalid)
		}
	}
	if len(b) > MaxPayloadBytes {
		return "", fmt.Errorf("%w: Nutzdaten größer als %d Byte", ErrInvalid, MaxPayloadBytes)
	}
	tenant, err := pgid.Parse(tenantID)
	if err != nil {
		return "", fmt.Errorf("%w: tenant_id: %v", ErrInvalid, err)
	}
	id, err := coredb.New(tx).InsertOutboxEvent(ctx, coredb.InsertOutboxEventParams{TenantID: tenant, EventType: eventType, Payload: b})
	if err != nil {
		return "", fmt.Errorf("outbox: schreiben: %w", err)
	}
	return pgid.String(id), nil
}

// Event ist ein zugestelltes Event.
type Event struct {
	TenantID  string
	ID        string
	Type      string
	Attempt   int32
	CreatedAt time.Time
	Payload   json.RawMessage
}

// Consumer empfängt Events. Handle läuft in einer Transaktion mit dem
// Tenant-Kontext des Events (Rolle daemonica_worker); seine Wirkung wird
// zusammen mit der Inbox-Markierung festgeschrieben.
type Consumer struct {
	Name   string   // eindeutig und stabil, z. B. "notifications.mail"
	Types  []string // Event-Typen; leer = alle
	Handle func(ctx context.Context, tx pgx.Tx, ev Event) error
}

func (c Consumer) wants(t string) bool { return len(c.Types) == 0 || slices.Contains(c.Types, t) }

// RelayConfig steuert den Relay. Nullwerte bedeuten Standardwerte.
type RelayConfig struct {
	Lease        time.Duration // Standard 60 s
	Batch        int           // Standard 50
	PollInterval time.Duration // Standard 1 s
}

// Relay stellt Events zu. pool muss als daemonica_worker verbunden sein.
type Relay struct {
	pool      *pgxpool.Pool
	signer    *tenantctx.Signer
	logger    *slog.Logger
	cfg       RelayConfig
	consumers []Consumer
}

// NewRelay erzeugt einen Relay.
func NewRelay(pool *pgxpool.Pool, signer *tenantctx.Signer, logger *slog.Logger, cfg RelayConfig, consumers ...Consumer) (*Relay, error) {
	if cfg.Lease <= 0 {
		cfg.Lease = 60 * time.Second
	}
	if cfg.Batch <= 0 {
		cfg.Batch = 50
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	seen := map[string]bool{}
	for _, c := range consumers {
		if len(c.Name) > 100 || !consumerRe.MatchString(c.Name) || c.Handle == nil || seen[c.Name] {
			return nil, fmt.Errorf("outbox: ungültiger oder doppelter Empfänger %q", c.Name)
		}
		seen[c.Name] = true
	}
	return &Relay{pool: pool, signer: signer, logger: logger, cfg: cfg, consumers: consumers}, nil
}

// Run stellt zu, bis ctx endet.
func (r *Relay) Run(ctx context.Context) error {
	for {
		n, err := r.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			r.logger.Error("outbox_claim_failed", slog.String("error", err.Error()))
		}
		if n > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(r.cfg.PollInterval):
		}
	}
}

// RunOnce holt einmal bis zu Batch Events ab und stellt sie zu.
func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	q := coredb.New(r.pool)
	claimed, err := q.ClaimOutbox(ctx, coredb.ClaimOutboxParams{
		MaxRows: int32(r.cfg.Batch), // #nosec G115 -- Batch ist klein
		Lease:   pgtype.Interval{Microseconds: r.cfg.Lease.Microseconds(), Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("outbox: abholen: %w", err)
	}
	for _, c := range claimed {
		r.deliver(ctx, c)
	}
	return len(claimed), nil
}

func (r *Relay) deliver(ctx context.Context, c coredb.ClaimOutboxRow) {
	tenant, id := pgid.String(c.TenantID), pgid.String(c.ID)
	log := r.logger.With(slog.String("event_id", id), slog.String("tenant_id", tenant), slog.String("event_type", c.EventType))
	var failed []string
	for _, cons := range r.consumers {
		if !cons.wants(c.EventType) {
			continue
		}
		err := r.signer.InTx(ctx, r.pool, []string{tenant}, func(tx pgx.Tx) error {
			q := coredb.New(tx)
			n, err := q.MarkInboxProcessed(ctx, coredb.MarkInboxProcessedParams{TenantID: c.TenantID, Consumer: cons.Name, EventID: c.ID})
			if err != nil {
				return fmt.Errorf("inbox: %w", err)
			}
			if n == 0 {
				return nil // schon verarbeitet (erneute Zustellung)
			}
			row, err := q.GetOutboxPayload(ctx, coredb.GetOutboxPayloadParams{TenantID: c.TenantID, ID: c.ID})
			if err != nil {
				return fmt.Errorf("event lesen: %w", err)
			}
			return runConsumer(ctx, cons, tx, Event{
				TenantID: tenant, ID: id, Type: c.EventType, Attempt: c.Attempts,
				CreatedAt: row.CreatedAt.Time, Payload: row.Payload,
			})
		})
		if err != nil {
			failed = append(failed, cons.Name+": "+err.Error())
			log.Warn("outbox_consumer_failed", slog.String("consumer", cons.Name), slog.String("error", err.Error()))
		}
	}
	q := coredb.New(r.pool)
	if len(failed) > 0 {
		res, err := q.NackOutbox(ctx, coredb.NackOutboxParams{PTenant: c.TenantID, PID: c.ID, PToken: c.LeaseToken, ErrorText: strings.Join(failed, "; ")})
		if err != nil {
			log.Error("outbox_nack_failed", slog.String("error", err.Error()))
		} else if res == "dead" {
			log.Error("outbox_event_dead")
		}
		return
	}
	ok, err := q.AckOutbox(ctx, coredb.AckOutboxParams{PTenant: c.TenantID, PID: c.ID, PToken: c.LeaseToken})
	switch {
	case err != nil:
		log.Error("outbox_ack_failed", slog.String("error", err.Error()))
	case !ok:
		// Ein anderer Relay hat die Lease übernommen; die Inbox verhindert doppelte Wirkung.
		log.Warn("outbox_lease_lost")
	}
}

func runConsumer(ctx context.Context, c Consumer, tx pgx.Tx, ev Event) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("consumer panic: %v", p)
		}
	}()
	return c.Handle(ctx, tx, ev)
}
