// Package pgstore verbindet den Agent-Hub aus PoC B mit der PostgreSQL-
// Befehlswarteschlange aus PoC C. Mandant und Gerät stammen ausschließlich aus
// dem verifizierten Gerätezertifikat (pki.Identity); jede Abfrage läuft im
// signierten Mandantenkontext (ADR-0022, Proposed) unter RLS.
//
// PoC-Code, kein Produktcode.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context/tenantctx"
	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/c-job-queue/queue"
)

// Channel ist der NOTIFY-Kanal aus Migration 00003.
const Channel = "daemonica_agent_commands"

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

var ErrBadIdentity = errors.New("pgstore: identity is not a tenant/device UUID pair")

// Store implementiert gateway.Store. Pool verbindet als daemonica_app.
type Store struct {
	Pool   *pgxpool.Pool
	Signer tenantctx.Signer
	gw     queue.Gateway
}

func New(pool *pgxpool.Pool, signer tenantctx.Signer) *Store {
	return &Store{Pool: pool, Signer: signer, gw: queue.Gateway{Pool: pool, Signer: signer}}
}

func checkIdent(id pki.Identity) error {
	if !isUUID(id.Tenant) || !isUUID(id.Device) {
		return ErrBadIdentity
	}
	return nil
}

// SessionStarted macht unbestätigte Zustellungen sofort wieder fällig: Die alte
// Sitzung ist weg, ihr Ergebnis kommt nicht mehr (oder als Wiederholung, die der
// Agent dedupliziert).
func (s *Store) SessionStarted(ctx context.Context, id pki.Identity) error {
	if err := checkIdent(id); err != nil {
		return err
	}
	return s.Signer.InTx(ctx, s.Pool, []string{id.Tenant}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE q.agent_commands SET redeliver_after = clock_timestamp()
			WHERE tenant_id = $1 AND device_id = $2 AND status = 'delivered'`, id.Tenant, id.Device)
		return err
	})
}

// Due holt fällige Befehle (queued, oder delivered nach ack_timeout); nie abgelaufene.
func (s *Store) Due(ctx context.Context, id pki.Identity, limit int) ([]*pb.Command, error) {
	if err := checkIdent(id); err != nil {
		return nil, err
	}
	cmds, err := s.gw.Fetch(ctx, id.Tenant, id.Device, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*pb.Command, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, &pb.Command{Id: c.ID, Kind: c.Kind, Payload: c.Payload, ExpiresUnixMs: c.ExpiresAt.UnixMilli()})
	}
	return out, nil
}

// Result speichert das Ergebnis idempotent. Fremde, unbekannte oder ungültige
// Befehls-IDs ändern nichts (applied=false) und sind kein Fehler, damit ein
// fehlerhafter Agent keine Endlosschleife aus Neuzustellungen auslöst.
func (s *Store) Result(ctx context.Context, id pki.Identity, r *pb.CommandResult) (bool, error) {
	if err := checkIdent(id); err != nil {
		return false, err
	}
	cmdID := strings.ToLower(r.GetCommandId())
	if !isUUID(cmdID) {
		return false, nil
	}
	res, err := json.Marshal(map[string]any{"output": string(r.GetOutput()), "replayed": r.GetReplayed()})
	if err != nil {
		return false, err
	}
	return s.gw.Report(ctx, id.Tenant, id.Device, cmdID, r.GetSuccess(), res)
}

// RegisterDevice legt ein neu enrolltes Gerät im Mandantenkontext an.
func (s *Store) RegisterDevice(ctx context.Context, tenant, device string) error {
	if !isUUID(tenant) || !isUUID(device) {
		return ErrBadIdentity
	}
	return s.Signer.InTx(ctx, s.Pool, []string{tenant}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO q.devices (tenant_id, id) VALUES ($1, $2)`, tenant, device)
		return err
	})
}

// Listen wartet auf NOTIFY und ruft wake(tenant, device) auf. Bei Verbindungsabbruch
// wird nach einer Sekunde neu verbunden; verpasste Benachrichtigungen fängt das
// Polling des Hubs (PollInterval) auf. Endet mit ctx.
func Listen(ctx context.Context, pool *pgxpool.Pool, wake func(tenant, device string)) {
	for ctx.Err() == nil {
		_ = listenOnce(ctx, pool, wake)
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func listenOnce(ctx context.Context, pool *pgxpool.Pool, wake func(tenant, device string)) error {
	pc, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// Die Verbindung hat LISTEN-Zustand und darf nicht in den Pool zurück.
	conn := pc.Hijack()
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		tenant, device, ok := strings.Cut(n.Payload, "/")
		if ok {
			wake(tenant, device)
		}
	}
}
