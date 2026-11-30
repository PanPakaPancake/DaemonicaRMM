// Package latency misst die Fernsteuerung über einen eigenen TURN-Relay mit
// verschiedenen Transporten (UDP, TCP, TLS über Port 443 hinter einer
// SNI-Weiterleitung) bei simuliert schlechter Leitung (PoC I, E-09).
//
// PoC-Code, kein Produktcode.
package latency

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"time"

	"github.com/pion/turn/v4"
)

const (
	Realm    = "daemonica"
	TURNHost = "turn.daemonica.test"
	User     = "poc-i"
	Pass     = "nur-fuer-den-test" // Testwert ohne Bedeutung; PoC E zeigt kurzlebige HMAC-Zugangsdaten
)

// Relay ist ein TURN-Server mit drei Eingängen: UDP und TCP auf 3478 und TLS auf 5349.
// Er läuft in run.sh als eigener Prozess im Netz-Namespace „Server“ (cmd/relay).
// Port 443 gehört der SNI-Weiterleitung, die TLS-Verbindungen an 5349 durchreicht
// (wie in E-03/E-09 beschlossen: der Proxy packt TLS nicht aus).
type Relay struct {
	srv *turn.Server
}

func StartRelay(ip string, tlsCfg *tls.Config) (*Relay, error) {
	gen := func() turn.RelayAddressGenerator {
		return &turn.RelayAddressGeneratorStatic{RelayAddress: net.ParseIP(ip), Address: ip}
	}
	// Nur Relay-zu-Relay; PoC E prüft die vollständige Weiterleitungs-Richtlinie.
	permit := func(_ net.Addr, peer net.IP) bool { return peer.Equal(net.ParseIP(ip)) }

	udp, err := net.ListenPacket("udp4", ip+":3478")
	if err != nil {
		return nil, err
	}
	tcp, err := net.Listen("tcp4", ip+":3478")
	if err != nil {
		return nil, err
	}
	tl, err := tls.Listen("tcp4", "127.0.0.1:5349", tlsCfg) // nur über die SNI-Weiterleitung erreichbar
	if err != nil {
		return nil, err
	}
	key := turn.GenerateAuthKey(User, Realm, Pass)
	srv, err := turn.NewServer(turn.ServerConfig{
		Realm: Realm,
		AuthHandler: func(u, _ string, _ net.Addr) ([]byte, bool) {
			return key, u == User
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp, RelayAddressGenerator: gen(), PermissionHandler: permit}},
		ListenerConfigs: []turn.ListenerConfig{
			{Listener: tcp, RelayAddressGenerator: gen(), PermissionHandler: permit},
			{Listener: tl, RelayAddressGenerator: gen(), PermissionHandler: permit},
		},
	})
	if err != nil {
		return nil, err
	}
	return &Relay{srv: srv}, nil
}

func (r *Relay) Close() error { return r.srv.Close() }

// MakeTestPKI erzeugt eine Test-CA und ein Serverzertifikat für TURNHost. Die CA wird als
// Datei abgelegt; der Messprozess setzt SSL_CERT_FILE darauf, damit pion/ice das
// Zertifikat ganz normal prüft (kein InsecureSkipVerify).
func MakeTestPKI(dir string) (*tls.Config, string, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "PoC I Test-CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, "", err
	}
	ca, _ := x509.ParseCertificate(caDER)
	srvKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	srvTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: TURNHost},
		DNSNames:     []string{TURNHost},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTpl, ca, &srvKey.PublicKey, caKey)
	if err != nil {
		return nil, "", err
	}
	caFile := dir + "/ca.pem"
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600); err != nil {
		return nil, "", err
	}
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{srvDER}, PrivateKey: srvKey}},
	}
	return cfg, caFile, nil
}
