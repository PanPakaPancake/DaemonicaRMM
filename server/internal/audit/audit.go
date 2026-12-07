// Package audit schreibt und prüft das Audit-Log (Phase 1 / M4).
//
// Einträge werden nur angehängt. Reihenfolge, Zeitstempel und die Hash-Kette
// setzt die Datenbank (Migration 00003); dieses Paket prüft die fachlichen
// Felder vorab und verhindert, dass offensichtliche Geheimnisse in den Details
// landen. Alle Aufrufe laufen in einer Transaktion mit signiertem
// Tenant-Kontext (tenantctx), meist in derselben Transaktion wie die
// protokollierte Änderung: Rollt sie zurück, verschwindet auch der Eintrag.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/pgid"
)

// ActorType beschreibt, wer gehandelt hat.
type ActorType string

// Mögliche Akteure.
const (
	ActorUser           ActorType = "user"
	ActorServiceAccount ActorType = "service_account"
	ActorAgent          ActorType = "agent"
	ActorSystem         ActorType = "system"
)

// Outcome ist das Ergebnis der Aktion.
type Outcome string

// Mögliche Ergebnisse.
const (
	Success Outcome = "success"
	Failure Outcome = "failure"
	Denied  Outcome = "denied"
)

// MaxDetailsBytes entspricht der Grenze in der Datenbank.
const MaxDetailsBytes = 16384

var (
	actionRe     = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	targetTypeRe = regexp.MustCompile(`^[a-z][a-z0-9_.]*$`)
	requestIDRe  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	// Schlüsselnamen, unter denen erfahrungsgemäß Geheimnisse landen.
	sensitiveKeyRe = regexp.MustCompile(`(?i)(passw|secret|token|api[_-]?key|private[_-]?key|credential|authorization|cookie|session|otp|totp|recovery[_-]?code)`)
)

// ErrInvalid meldet einen ungültigen Eintrag.
var ErrInvalid = errors.New("audit: ungültiger Eintrag")

// Event ist ein neuer Audit-Eintrag.
type Event struct {
	TenantID   string
	ActorType  ActorType
	ActorID    string // z. B. Benutzer-ID; leer bei system
	Action     string // z. B. "tenant.rename" (Modul.Aktion)
	TargetType string // z. B. "tenant"
	TargetID   string
	Outcome    Outcome
	RequestID  string // serverseitige Request-ID, falls vorhanden
	// Details: nur nicht geheime Zusatzangaben (z. B. alter/neuer Name).
	// Schlüssel wie "password" oder "token" werden abgewiesen.
	Details map[string]any
}

func (e Event) validate() ([]byte, error) {
	bad := func(format string, args ...any) ([]byte, error) {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
	}
	switch e.ActorType {
	case ActorUser, ActorServiceAccount, ActorAgent:
		if e.ActorID == "" || len(e.ActorID) > 200 {
			return bad("actor_id fehlt oder ist zu lang")
		}
	case ActorSystem:
		if len(e.ActorID) > 200 {
			return bad("actor_id zu lang")
		}
	default:
		return bad("unbekannter actor_type %q", e.ActorType)
	}
	if len(e.Action) > 100 || !actionRe.MatchString(e.Action) {
		return bad("action %q entspricht nicht <modul>.<aktion>", e.Action)
	}
	if e.TargetType != "" && (len(e.TargetType) > 100 || !targetTypeRe.MatchString(e.TargetType)) {
		return bad("ungültiger target_type")
	}
	if len(e.TargetID) > 200 {
		return bad("target_id zu lang")
	}
	switch e.Outcome {
	case Success, Failure, Denied:
	default:
		return bad("unbekanntes outcome %q", e.Outcome)
	}
	if e.RequestID != "" && !requestIDRe.MatchString(e.RequestID) {
		return bad("ungültige request_id")
	}
	if key, ok := findSensitiveKey(e.Details); ok {
		return bad("Details enthalten möglicherweise ein Geheimnis (Schlüssel %q)", key)
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	b, err := json.Marshal(details)
	if err != nil {
		return bad("Details nicht als JSON darstellbar: %v", err)
	}
	if len(b) > MaxDetailsBytes {
		return bad("Details größer als %d Byte", MaxDetailsBytes)
	}
	return b, nil
}

// findSensitiveKey durchsucht Objekte und Listen rekursiv nach verdächtigen Schlüsseln.
func findSensitiveKey(v any) (string, bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if sensitiveKeyRe.MatchString(k) {
				return k, true
			}
			if key, ok := findSensitiveKey(val); ok {
				return key, true
			}
		}
	case []any:
		for _, val := range x {
			if key, ok := findSensitiveKey(val); ok {
				return key, true
			}
		}
	}
	return "", false
}

// Append hängt einen Eintrag an. tx muss den Tenant-Kontext von e.TenantID tragen.
func Append(ctx context.Context, tx pgx.Tx, e Event) error {
	details, err := e.validate()
	if err != nil {
		return err
	}
	tenant, err := pgid.Parse(e.TenantID)
	if err != nil {
		return fmt.Errorf("%w: tenant_id: %v", ErrInvalid, err)
	}
	err = coredb.New(tx).AppendAuditEvent(ctx, coredb.AppendAuditEventParams{
		TenantID:   tenant,
		ActorType:  string(e.ActorType),
		ActorID:    pgid.Text(e.ActorID),
		Action:     e.Action,
		TargetType: pgid.Text(e.TargetType),
		TargetID:   pgid.Text(e.TargetID),
		Outcome:    string(e.Outcome),
		RequestID:  pgid.Text(e.RequestID),
		Details:    details,
	})
	if err != nil {
		return fmt.Errorf("audit: anhängen: %w", err)
	}
	return nil
}

// Record ist ein gespeicherter Eintrag.
type Record struct {
	Seq        int64
	ID         string
	OccurredAt time.Time
	ActorType  ActorType
	ActorID    string
	Action     string
	TargetType string
	TargetID   string
	Outcome    Outcome
	RequestID  string
	Details    json.RawMessage
}

// List liefert bis zu limit Einträge nach Sequenznummer afterSeq.
func List(ctx context.Context, tx pgx.Tx, tenantID string, afterSeq int64, limit int32) ([]Record, error) {
	tenant, err := pgid.Parse(tenantID)
	if err != nil {
		return nil, err
	}
	rows, err := coredb.New(tx).ListAuditEvents(ctx, coredb.ListAuditEventsParams{TenantID: tenant, AfterSeq: afterSeq, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(rows))
	for _, r := range rows {
		out = append(out, Record{
			Seq: r.Seq, ID: pgid.String(r.ID), OccurredAt: r.OccurredAt.Time,
			ActorType: ActorType(r.ActorType), ActorID: r.ActorID.String, Action: r.Action,
			TargetType: r.TargetType.String, TargetID: r.TargetID.String, Outcome: Outcome(r.Outcome),
			RequestID: r.RequestID.String, Details: r.Details,
		})
	}
	return out, nil
}

// Verification ist das Ergebnis einer Kettenprüfung.
type Verification struct {
	Checked     int64
	OK          bool
	FirstBadSeq int64  // nur wenn !OK
	Reason      string // gap, prev_hash, hash oder head
}

// Verify prüft die gesamte Hash-Kette eines Mandanten.
func Verify(ctx context.Context, tx pgx.Tx, tenantID string) (Verification, error) {
	tenant, err := pgid.Parse(tenantID)
	if err != nil {
		return Verification{}, err
	}
	r, err := coredb.New(tx).VerifyAuditChain(ctx, tenant)
	if err != nil {
		return Verification{}, fmt.Errorf("audit: prüfen: %w", err)
	}
	v := Verification{Checked: r.Checked, OK: r.Reason == ""}
	if !v.OK {
		v.FirstBadSeq, v.Reason = r.FirstBadSeq, r.Reason
	}
	return v, nil
}
