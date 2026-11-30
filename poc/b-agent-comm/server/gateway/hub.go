// Package gateway enthält die transportunabhängige Sitzungslogik (Hub) und die
// beiden Transportadapter gRPC und WebSocket. Beide Adapter übergeben nur
// Nachrichten an den Hub; Autorisierung, Reihenfolge, IDs und Befehlssemantik
// existieren genau einmal (ADR-0008).
//
// PoC-Code, kein Produktcode. Befehle liegen hier im Speicher; die persistente
// Variante ist PoC C.
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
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

type command struct {
	pb         *pb.Command
	acked      bool
	deliveries int
	results    int
}

type session struct {
	id        string
	ident     pki.Identity
	transport string
	conn      Conn
	out       chan *pb.ServerMessage
	cancel    context.CancelFunc
}

type Hub struct {
	CA                *pki.CA
	HeartbeatInterval time.Duration
	Events            chan Event
	// Nur für Tests: Ergebnisse verwerfen, um eine verlorene Bestätigung zu simulieren.
	DropResultsForTest atomic.Bool

	mu       sync.Mutex
	sessions map[string]*session   // device -> aktive Sitzung
	commands map[string][]*command // device -> Befehle
}

func NewHub(ca *pki.CA) *Hub {
	return &Hub{CA: ca, HeartbeatInterval: time.Second, Events: make(chan Event, 1000),
		sessions: map[string]*session{}, commands: map[string][]*command{}}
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

// Enqueue legt einen Befehl an und stellt ihn sofort zu, falls das Gerät online ist.
func (h *Hub) Enqueue(device, kind string, payload []byte) string {
	c := &command{pb: &pb.Command{Id: newID(), Kind: kind, Payload: payload,
		ExpiresUnixMs: time.Now().Add(time.Hour).UnixMilli()}}
	h.mu.Lock()
	h.commands[device] = append(h.commands[device], c)
	s := h.sessions[device]
	if s != nil {
		c.deliveries++
	}
	h.mu.Unlock()
	if s != nil {
		h.trySend(s, &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Command{Command: c.pb}})
	}
	return c.pb.Id
}

// CommandStats liefert Zustellungen, Ergebnisse und Ack-Status.
func (h *Hub) CommandStats(device, id string) (deliveries, results int, acked bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.commands[device] {
		if c.pb.Id == id {
			return c.deliveries, c.results, c.acked
		}
	}
	return 0, 0, false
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
		out: make(chan *pb.ServerMessage, 256), cancel: cancel}

	// 2. Eine Sitzung pro Gerät: eine neue ersetzt die alte.
	h.mu.Lock()
	if old := h.sessions[ident.Device]; old != nil {
		old.cancel()
	}
	h.sessions[ident.Device] = s
	var pending []*pb.Command
	for _, cmd := range h.commands[ident.Device] {
		if !cmd.acked {
			cmd.deliveries++
			pending = append(pending, cmd.pb)
		}
	}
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
	// Unbestätigte Befehle erneut zustellen (at-least-once).
	for _, cmd := range pending {
		s.out <- &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Command{Command: cmd}}
	}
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
				h.handleResult(ident.Device, transport, b.CommandResult)
				s.out <- &pb.ServerMessage{MessageId: newID(), Body: &pb.ServerMessage_Ack{Ack: &pb.Ack{CommandId: b.CommandResult.GetCommandId()}}}
			default:
				h.trySend(s, errMsg(pb.Error_CODE_PROTOCOL_VIOLATION, "unexpected message"))
			}
		}
	}
}

func (h *Hub) handleResult(device, transport string, r *pb.CommandResult) {
	h.mu.Lock()
	for _, cmd := range h.commands[device] { // nur Befehle DIESES Geräts
		if cmd.pb.Id == r.GetCommandId() {
			cmd.results++
			cmd.acked = true
		}
	}
	h.mu.Unlock()
	h.emit(Event{Kind: "result", Device: device, Transport: transport, CommandID: r.GetCommandId(), Replayed: r.GetReplayed()})
}
