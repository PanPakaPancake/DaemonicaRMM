package gateway

import (
	"context"
	"sync"
	"time"

	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

// Store ist die Befehlsquelle des Hubs. Jede Methode erhält die Identität aus dem
// verifizierten Gerätezertifikat; ein Store darf nur Befehle genau dieses Mandanten
// und Geräts liefern oder ändern.
type Store interface {
	// SessionStarted: Eine neue Sitzung beginnt. Bisher zugestellte, unbestätigte
	// Befehle gelten als verloren und werden beim nächsten Due erneut geliefert.
	SessionStarted(ctx context.Context, ident pki.Identity) error
	// Due liefert fällige Befehle und markiert sie als zugestellt.
	Due(ctx context.Context, ident pki.Identity, limit int) ([]*pb.Command, error)
	// Result speichert ein Ergebnis. applied=false: schon bekannt oder nicht
	// zuständig (fremde/unbekannte ID); das ist kein Fehler.
	Result(ctx context.Context, ident pki.Identity, r *pb.CommandResult) (applied bool, err error)
}

// MemStore hält Befehle im Speicher (Transporttests aus PoC B).
type MemStore struct {
	mu       sync.Mutex
	commands map[string][]*memCommand // device -> Befehle
}

type memCommand struct {
	pb         *pb.Command
	delivered  bool // in der aktuellen Sitzung zugestellt
	acked      bool
	deliveries int
	results    int
}

func NewMemStore() *MemStore { return &MemStore{commands: map[string][]*memCommand{}} }

func (m *MemStore) Add(device, kind string, payload []byte, expires time.Time) string {
	c := &memCommand{pb: &pb.Command{Id: newID(), Kind: kind, Payload: payload, ExpiresUnixMs: expires.UnixMilli()}}
	m.mu.Lock()
	m.commands[device] = append(m.commands[device], c)
	m.mu.Unlock()
	return c.pb.Id
}

func (m *MemStore) Stats(device, id string) (deliveries, results int, acked bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.commands[device] {
		if c.pb.Id == id {
			return c.deliveries, c.results, c.acked
		}
	}
	return 0, 0, false
}

func (m *MemStore) SessionStarted(_ context.Context, ident pki.Identity) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.commands[ident.Device] {
		c.delivered = false
	}
	return nil
}

// Due liefert bewusst auch abgelaufene Befehle: Der MemStore dient dazu, die
// Ablaufprüfung im Agent zu testen. Der PostgreSQL-Store liefert sie nie.
func (m *MemStore) Due(_ context.Context, ident pki.Identity, limit int) ([]*pb.Command, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*pb.Command
	for _, c := range m.commands[ident.Device] {
		if len(out) == limit {
			break
		}
		if !c.acked && !c.delivered {
			c.delivered = true
			c.deliveries++
			out = append(out, c.pb)
		}
	}
	return out, nil
}

func (m *MemStore) Result(_ context.Context, ident pki.Identity, r *pb.CommandResult) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.commands[ident.Device] { // nur Befehle DIESES Geräts
		if c.pb.Id == r.GetCommandId() && !c.acked {
			c.acked = true
			c.results++
			return true, nil
		}
	}
	return false, nil
}
