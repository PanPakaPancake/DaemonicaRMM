// Package relay ist ein selbst gehosteter TURN-Relay für die Fernsteuerung
// (PoC E). Grundsätze aus CLAUDE.md Abschnitt 7: Relay-only ist Standard,
// keine fremde Infrastruktur.
//
//   - Kurzlebige Zugangsdaten je Sitzung (HMAC-SHA256 über
//     "<ablauf>:<mandant>:<sitzung>"), maximale Gültigkeit begrenzt.
//   - Der Relay leitet nur zu sich selbst (Relay-zu-Relay) und zu öffentlichen
//     Adressen weiter, nie zu privaten, Loopback-, Link-Local- oder Metadaten-
//     Adressen (Schutz gegen SSRF über TURN).
//
// PoC-Code, kein Produktcode.
package relay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pion/turn/v4"
)

const Realm = "daemonica"

// MaxTTL begrenzt die Gültigkeit von Zugangsdaten, auch wenn der Aussteller mehr verlangt.
const MaxTTL = 12 * time.Hour

type Server struct {
	srv     *turn.Server
	secret  []byte
	relayIP netip.Addr
	Addr    string

	Denied   atomic.Int64 // abgelehnte Permissions (Zieladresse nicht erlaubt)
	AuthFail atomic.Int64 // abgelehnte Anmeldungen
}

// Start startet den Relay auf listen (UDP), Relay-Adressen auf relayIP.
func Start(listen string, relayIP string, secret []byte) (*Server, error) {
	if len(secret) < 32 {
		return nil, errors.New("relay: secret must be at least 32 bytes")
	}
	ip, err := netip.ParseAddr(relayIP)
	if err != nil {
		return nil, err
	}
	pc, err := net.ListenPacket("udp4", listen)
	if err != nil {
		return nil, err
	}
	s := &Server{secret: secret, relayIP: ip, Addr: pc.LocalAddr().String()}
	s.srv, err = turn.NewServer(turn.ServerConfig{
		Realm:       Realm,
		AuthHandler: s.auth,
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn:            pc,
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{RelayAddress: net.ParseIP(relayIP), Address: relayIP},
			PermissionHandler:     s.permit,
		}},
	})
	if err != nil {
		pc.Close()
		return nil, err
	}
	return s, nil
}

func (s *Server) Close() error { return s.srv.Close() }

// Allocations liefert die Zahl aktiver Relay-Zuweisungen.
func (s *Server) Allocations() int { return s.srv.AllocationCount() }

func (s *Server) password(username string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(username))
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}

// Credentials stellt Zugangsdaten für eine Fernsteuerungssitzung aus. Im Produkt
// erzeugt sie der Server nach Berechtigungsprüfung und Freigabe der Sitzung.
func (s *Server) Credentials(tenant, session string, ttl time.Duration) (username, password string) {
	ttl = min(ttl, MaxTTL)
	username = fmt.Sprintf("%d:%s:%s", time.Now().Add(ttl).Unix(), tenant, session)
	return username, s.password(username)
}

// CredentialsExpiringAt ist nur für Negativtests (abgelaufene Daten).
func (s *Server) CredentialsExpiringAt(tenant, session string, at time.Time) (string, string) {
	username := fmt.Sprintf("%d:%s:%s", at.Unix(), tenant, session)
	return username, s.password(username)
}

func (s *Server) auth(username, realm string, _ net.Addr) ([]byte, bool) {
	parts := strings.SplitN(username, ":", 3)
	if len(parts) != 3 || realm != Realm {
		s.AuthFail.Add(1)
		return nil, false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	now := time.Now()
	if err != nil || exp < now.Unix() || exp > now.Add(MaxTTL+time.Minute).Unix() {
		s.AuthFail.Add(1)
		return nil, false
	}
	return turn.GenerateAuthKey(username, realm, s.password(username)), true
}

// Allowed entscheidet, ob der Relay Daten an peer weiterleiten darf.
func (s *Server) Allowed(peer netip.Addr) bool {
	peer = peer.Unmap()
	if peer == s.relayIP {
		return true // Relay-zu-Relay (beide Seiten relay-only)
	}
	switch {
	case peer.IsLoopback(), peer.IsPrivate(), peer.IsLinkLocalUnicast(), peer.IsLinkLocalMulticast(),
		peer.IsMulticast(), peer.IsUnspecified(), peer.IsInterfaceLocalMulticast():
		return false
	}
	// Carrier-Grade-NAT 100.64.0.0/10 und 0.0.0.0/8 ebenfalls sperren.
	for _, p := range []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8")} {
		if p.Contains(peer) {
			return false
		}
	}
	return true
}

func (s *Server) permit(_ net.Addr, peerIP net.IP) bool {
	a, ok := netip.AddrFromSlice(peerIP)
	if ok && s.Allowed(a) {
		return true
	}
	s.Denied.Add(1)
	return false
}
