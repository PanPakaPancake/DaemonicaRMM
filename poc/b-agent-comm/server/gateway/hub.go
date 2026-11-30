// Package gateway enthält die transportunabhängige Sitzungslogik (Hub) und die
// beiden Transportadapter gRPC und WebSocket. Beide Adapter übergeben nur
// Nachrichten an den Hub; Autorisierung, Reihenfolge, IDs und Befehlssemantik
// existieren genau einmal (ADR-0008).
//
// PoC-Code, kein Produktcode. Woher Befehle kommen, entscheidet ein Store:
// MemStore (Speicher, für die Transporttests) oder der PostgreSQL-Store aus
// poc/c-e2e (persistente Agent Command Queue aus PoC C).
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	mrand "math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

const ProtocolMajor, ProtocolMinor = 1, 0

// Conn ist das, was ein Transportadapter dem Hub bereitstellt.
type Conn interface {
	Send(*pb.ServerMessage) error
	Recv() (*pb.AgentMessage, error)
	Close(reason string)
}

// Event dient Tests und späterem Audit.
type Event struct {
	Kind      string // connected, disconnected, result, rejected
	Device    string
	Transport string
	CommandID string
	Replayed  bool
	Detail    string
}

type session struct {
	id        string
	ident     pki.Identity
	transport string
	conn      Conn
	out       chan *pb.ServerMessage
	cancel    context.CancelFunc
	kick      chan struct{}
}

type Hub struct {
	CA                *pki.CA
	Store             Store
	HeartbeatInterval time.Duration
	// PollInterval: Sicherheitsnetz, falls eine Benachrichtigung (Notify) verloren geht.
	PollInterval time.Duration
	Events       chan Event
	// Nur für Tests: Ergebnisse verwerfen, um eine verlorene Bestätigung zu simulieren.
	DropResultsForTest atomic.Bool

	mu       sync.Mutex
	sessions map[string]*session // device -> aktive Sitzung
	mem      *MemStore
}

// NewHub erzeugt einen Hub mit MemStore. Für einen anderen Store danach Hub.Store setzen.
func NewHub(ca *pki.CA) *Hub {
	m := NewMemStore()
	return &Hub{CA: ca, Store: m, mem: m, HeartbeatInterval: time.Second, PollInterval: 5 * time.Second,
		Events: make(chan Event, 1000), sessions: map[string]*session{}}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (h *Hub) emit(e Event) {
	select {
	case h.Events <- e:
	default:
	}
}

// Enqueue legt einen Befehl im MemStore an und weckt die Sitzung des Geräts.
func (h *Hub) Enqueue(device, kind string, payload []byte) string {
	return h.EnqueueExpiring(device, kind, payload, time.Now().Add(time.Hour))
}

// EnqueueExpiring wie Enqueue, mit Ablaufzeitpunkt (auch in der Vergangenheit, für Tests).
func (h *Hub) EnqueueExpiring(device, kind string, payload []byte, expires time.Time) string {
	id := h.mem.Add(device, kind, payload, expires)
	h.Notify(device)
	return id
}

// CommandStats liefert Zustellungen, angenommene Ergebnisse und Ack-Status (MemStore).
func (h *Hub) CommandStats(device, id string) (deliveries, results int, acked bool) {
	return h.mem.Stats(device, id)
}

// SessionCount liefert die Zahl aktiver Sitzungen (Messung, PoC F).
func (h *Hub) SessionCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sessions)
}

// Notify weckt die Sitzung eines Geräts, damit sie neue Befehle beim Store abfragt.
// Ein falscher oder doppelter Aufruf ist harmlos: Der Store liefert nur, was dem
// Gerät laut Zertifikatsidentität zusteht.
func (h *Hub) Notify(device string) {
	h.mu.Lock()
	s := h.sessions[device]
	h.mu.Unlock()
	if s != nil {
		select {
		case s.kick <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) trySend(s *session, m *pb.ServerMessage) {
	select {
	case s.out <- m:
	default:
		// Backpressure: Sendepuffer voll -> Sitzung beenden statt unbegrenzt puffern.
		s.cancel()
	}
}

// Revoke widerruft ein Zertifikat und beendet aktive Sitzungen damit sofort.
func (h *Hub) Revoke(serial string) {
	h.CA.Revoke(serial)
	h.mu.Lock()
	var victims []*session
	for _, s := range h.sessions {
		if s.ident.Serial == serial {
			victims = append(victims, s)
		}
	}
	h.mu.Unlock()
	for _, s := range victims {
		h.trySend(s, errMsg(pb.Error_CODE_REVOKED, "certificate revoked"))
		time.AfterFunc(100*time.Millisecond, s.cancel)
	}
}

func errMsg(code pb.Error_Code, msg string) *pb.ServerMessage {
	return &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Error{Error: &pb.Error{Code: code, Message: msg}}}
}

var ErrRejected = errors.New("gateway: session rejected")

// Serve betreibt eine Sitzung. ident stammt ausschließlich aus dem verifizierten
// Client-Zertifikat des Transportadapters.
func (h *Hub) Serve(parent context.Context, ident pki.Identity, transport string, c Conn) error {
	if h.CA.IsRevoked(ident.Serial) {
		_ = c.Send(errMsg(pb.Error_CODE_REVOKED, "certificate revoked"))
		h.emit(Event{Kind: "rejected", Device: ident.Device, Transport: transport, Detail: "revoked"})
		return ErrRejected
	}

	// 1. Hello innerhalb von 10 s.
	helloCh := make(chan *pb.AgentMessage, 1)
	errCh := make(chan error, 1)
	go func() {
		m, err := c.Recv()
		if err != nil {
			errCh <- err
			return
		}
		helloCh <- m
	}()
	var hello *pb.Hello
	select {
	case m := <-helloCh:
		hello = m.GetHello()
		if hello == nil {
			_ = c.Send(errMsg(pb.Error_CODE_PROTOCOL_VIOLATION, "first message must be hello"))
			return ErrRejected
		}
	case err := <-errCh:
		return err
	case <-time.After(10 * time.Second):
		return ErrRejected
	}
	if hello.GetProtocol().GetMajor() != ProtocolMajor {
		_ = c.Send(errMsg(pb.Error_CODE_INCOMPATIBLE_PROTOCOL, "unsupported protocol major version"))
		h.emit(Event{Kind: "rejected", Device: ident.Device, Transport: transport, Detail: "incompatible"})
		return ErrRejected
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	s := &session{id: newID(), ident: ident, transport: transport, conn: c,
		out: make(chan *pb.ServerMessage, 256), cancel: cancel, kick: make(chan struct{}, 1)}

	// 2. Eine Sitzung pro Gerät: eine neue ersetzt die alte.
	h.mu.Lock()
	if old := h.sessions[ident.Device]; old != nil {
		old.cancel()
	}
	h.sessions[ident.Device] = s
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.sessions[ident.Device] == s {
			delete(h.sessions, ident.Device)
		}
		h.mu.Unlock()
		h.emit(Event{Kind: "disconnected", Device: ident.Device, Transport: transport})
	}()

	// 3. Ein einziger Schreiber pro Sitzung (gRPC-Streams sind nicht nebenläufig beschreibbar).
	writerDone := make(chan error, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				writerDone <- ctx.Err()
				return
			case m := <-s.out:
				if err := c.Send(m); err != nil {
					writerDone <- err
					cancel()
					return
				}
			}
		}
	}()

	s.out <- &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Welcome{Welcome: &pb.Welcome{
		SessionId: s.id, TenantId: ident.Tenant, DeviceId: ident.Device,
		HeartbeatIntervalMs: uint32(h.HeartbeatInterval.Milliseconds()),
		ServerProtocol:      &pb.ProtocolVersion{Major: ProtocolMajor, Minor: ProtocolMinor},
	}}}
	// Neue Sitzung: Zustellungen der alten Sitzung gelten als verloren. Unbestätigte
	// Befehle sofort erneut zustellen (at-least-once), noch bevor Ergebnisse gelesen werden.
	if err := h.Store.SessionStarted(ctx, ident); err != nil {
		h.emit(Event{Kind: "store_error", Device: ident.Device, Transport: transport, Detail: err.Error()})
		c.Close("store unavailable")
		return err
	}
	if err := h.dispatch(ctx, s); err != nil {
		c.Close("store unavailable")
		return err
	}
	go h.dispatcher(ctx, s)
	h.emit(Event{Kind: "connected", Device: ident.Device, Transport: transport, Detail: hello.GetClaimedDeviceId()})

	// 4. Leser mit Heartbeat-Überwachung: 3 verpasste Intervalle -> Sitzung tot.
	msgs := make(chan *pb.AgentMessage)
	go func() {
		for {
			m, err := c.Recv()
			if err != nil {
				cancel()
				return
			}
			select {
			case msgs <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	deadline := time.NewTimer(3 * h.HeartbeatInterval)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			c.Close("session ended")
			return ctx.Err()
		case <-deadline.C:
			c.Close("heartbeat timeout")
			return errors.New("gateway: heartbeat timeout")
		case m := <-msgs:
			deadline.Reset(3 * h.HeartbeatInterval)
			switch b := m.Body.(type) {
			case *pb.AgentMessage_Heartbeat:
			case *pb.AgentMessage_CommandResult:
				if h.DropResultsForTest.Load() {
					continue
				}
				if !h.handleResult(ctx, ident, transport, b.CommandResult) {
					continue // nicht gespeichert -> kein Ack; Store stellt später erneut zu
				}
				h.trySend(s, &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Ack{Ack: &pb.Ack{CommandId: b.CommandResult.GetCommandId()}}})
			default:
				h.trySend(s, errMsg(pb.Error_CODE_PROTOCOL_VIOLATION, "unexpected message"))
			}
		}
	}
}

// handleResult speichert ein Ergebnis. true = gespeichert oder bereits bekannt
// (dann darf bestätigt werden); false = Speicherfehler (keine Bestätigung).
// Ergebnisse für fremde oder unbekannte Befehls-IDs ändert der Store nicht.
func (h *Hub) handleResult(ctx context.Context, ident pki.Identity, transport string, r *pb.CommandResult) bool {
	applied, err := h.Store.Result(ctx, ident, r)
	if err != nil {
		h.emit(Event{Kind: "store_error", Device: ident.Device, Transport: transport, CommandID: r.GetCommandId(), Detail: err.Error()})
		return false
	}
	detail := "applied"
	if !applied {
		detail = "ignored"
	}
	h.emit(Event{Kind: "result", Device: ident.Device, Transport: transport, CommandID: r.GetCommandId(), Replayed: r.GetReplayed(), Detail: detail})
	return true
}

// dispatch holt fällige Befehle beim Store und reiht sie in den Sendepuffer ein.
func (h *Hub) dispatch(ctx context.Context, s *session) error {
	cmds, err := h.Store.Due(ctx, s.ident, 100)
	if err != nil {
		h.emit(Event{Kind: "store_error", Device: s.ident.Device, Transport: s.transport, Detail: err.Error()})
		return err
	}
	for _, cmd := range cmds {
		select {
		case s.out <- &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Command{Command: cmd}}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// dispatcher fragt den Store bei Notify und spätestens alle PollInterval ab.
// Der erste Abfragezeitpunkt ist zufällig versetzt: Nach einem Wiederverbindungs-
// Sturm fragen sonst alle Sitzungen im Gleichtakt ab (Befund PoC F).
func (h *Hub) dispatcher(ctx context.Context, s *session) {
	t := time.NewTimer(time.Duration(mrand.Int64N(int64(h.PollInterval)) + 1))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-t.C:
			t.Reset(h.PollInterval)
		}
		if err := h.dispatch(ctx, s); err != nil && ctx.Err() == nil {
			// Speicherfehler: Sitzung bleibt bestehen; nächster Versuch beim nächsten Tick.
			continue
		}
	}
}
