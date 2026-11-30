// Package pki ist eine minimale interne CA für PoC B.
//
// PoC-Vereinfachung: eine einzige, im Speicher erzeugte CA. Das Produkt braucht laut
// SECURITY_BASELINE eine Offline-Root + Intermediate, Key Ceremony und Rotation (R-007).
package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// URI-SAN-Schema für Geräteidentitäten.
const uriPrefix = "urn:daemonica:device:"

type CA struct {
	Cert *x509.Certificate
	key  crypto.Signer

	mu      sync.Mutex
	revoked map[string]bool // Seriennummer (hex) -> widerrufen
}

func NewCA(name string) (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          randSerial(),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{Cert: cert, key: key, revoked: map[string]bool{}}, nil
}

func randSerial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n
}

// IssueServer erstellt ein Serverzertifikat für die angegebenen Hosts.
func (ca *CA) IssueServer(hosts []string) (certDER []byte, key crypto.Signer, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: randSerial(),
		Subject:      pkix.Name{CommonName: hosts[0]},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &k.PublicKey, ca.key)
	return der, k, err
}

// IssueDevice signiert einen CSR des Agents. Mandant und Gerät setzt der Server;
// alles, was der Agent im CSR-Subject angibt, wird ignoriert.
func (ca *CA) IssueDevice(csrDER []byte, tenant, device string, validity time.Duration) ([]byte, error) {
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, fmt.Errorf("pki: invalid csr: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("pki: csr signature: %w", err)
	}
	switch pub := csr.PublicKey.(type) {
	case *ecdsa.PublicKey:
		if pub.Curve != elliptic.P256() && pub.Curve != elliptic.P384() {
			return nil, errors.New("pki: unsupported curve")
		}
	default:
		return nil, errors.New("pki: only ECDSA P-256/P-384 device keys accepted")
	}
	u, err := url.Parse(uriPrefix + tenant + ":" + device)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: randSerial(),
		Subject:      pkix.Name{CommonName: "device " + device},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(validity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:         []*url.URL{u},
	}
	return x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, csr.PublicKey, ca.key)
}

// Identity ist die aus einem verifizierten Zertifikat abgeleitete Geräteidentität.
type Identity struct {
	Tenant string
	Device string
	Serial string
}

// IdentityFrom liest die Identität aus einem bereits durch TLS verifizierten Leaf-Zertifikat.
func IdentityFrom(cert *x509.Certificate) (Identity, error) {
	if len(cert.URIs) != 1 {
		return Identity{}, errors.New("pki: certificate must carry exactly one device URI")
	}
	s := cert.URIs[0].String()
	if !strings.HasPrefix(s, uriPrefix) {
		return Identity{}, errors.New("pki: not a device certificate")
	}
	parts := strings.Split(strings.TrimPrefix(s, uriPrefix), ":")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Identity{}, errors.New("pki: malformed device uri")
	}
	return Identity{Tenant: parts[0], Device: parts[1], Serial: cert.SerialNumber.Text(16)}, nil
}

func (ca *CA) Revoke(serialHex string) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	ca.revoked[serialHex] = true
}

func (ca *CA) IsRevoked(serialHex string) bool {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return ca.revoked[serialHex]
}
