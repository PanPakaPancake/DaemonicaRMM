package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

// Enroller verwaltet Einmal-Tokens. Gespeichert wird nur der SHA-256-Hash.
type Enroller struct {
	CA       *pki.CA
	Validity time.Duration
	// Register legt das Gerät im Inventar an (z. B. PostgreSQL), bevor das
	// Zertifikat ausgestellt wird. Fehler -> Enrollment abgelehnt. Optional.
	Register func(tenant, device string) error

	mu     sync.Mutex
	tokens map[[32]byte]tokenInfo
}

type tokenInfo struct {
	tenant  string
	expires time.Time
}

func NewEnroller(ca *pki.CA) *Enroller {
	return &Enroller{CA: ca, Validity: 90 * 24 * time.Hour, tokens: map[[32]byte]tokenInfo{}}
}

// NewToken erzeugt ein Einmal-Token für einen Mandanten (im Produkt: aus dem Portal).
func (e *Enroller) NewToken(tenant string, ttl time.Duration) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	e.mu.Lock()
	e.tokens[sha256.Sum256([]byte(tok))] = tokenInfo{tenant: tenant, expires: time.Now().Add(ttl)}
	e.mu.Unlock()
	return tok
}

var errEnroll = errors.New("enrollment rejected")

func (e *Enroller) Enroll(r *pb.EnrollRequest) (*pb.EnrollResponse, error) {
	// Direkter Zugriff über den Hash: Die Laufzeit hängt nicht vom Klartext-Token ab,
	// und ein Angreifer kann den SHA-256-Wert nicht gezielt annähern. Die frühere
	// lineare Suche mit konstantem Vergleich war O(Anzahl offener Tokens) (PoC F).
	h := sha256.Sum256([]byte(r.GetToken()))
	e.mu.Lock()
	info, found := e.tokens[h]
	delete(e.tokens, h) // Einmal-Token: auch bei späterem Fehler verbraucht
	e.mu.Unlock()
	if !found || time.Now().After(info.expires) {
		return nil, errEnroll // keine Unterscheidung nach außen
	}
	device := newUUID()
	if e.Register != nil {
		if err := e.Register(info.tenant, device); err != nil {
			return nil, errEnroll
		}
	}
	der, err := e.CA.IssueDevice(r.GetCsrDer(), info.tenant, device, e.Validity)
	if err != nil {
		return nil, errEnroll
	}
	return &pb.EnrollResponse{CertificateDer: der, CaCertificateDer: e.CA.Cert.Raw, TenantId: info.tenant, DeviceId: device}, nil
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	s := hex.EncodeToString(b)
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}
