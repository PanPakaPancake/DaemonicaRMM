package gateway

import (
	"crypto/tls"
	"crypto/x509"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

// ServerTLS: TLS 1.3, Client-Zertifikat optional (Enrollment ohne Zertifikat),
// aber wenn vorhanden, muss es von unserer CA stammen und darf nicht widerrufen sein.
// Die Sitzungs-Handler verlangen zusätzlich ein verifiziertes Zertifikat.
func ServerTLS(ca *pki.CA, hosts []string) (*tls.Config, error) {
	der, key, err := ca.IssueServer(hosts)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		ClientCAs:    pool,
		ClientAuth:   tls.VerifyClientCertIfGiven,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.VerifiedChains) > 0 {
				if _, err := pki.IdentityFrom(cs.VerifiedChains[0][0]); err != nil {
					return err
				}
				if ca.IsRevoked(cs.VerifiedChains[0][0].SerialNumber.Text(16)) {
					return errRevoked
				}
			}
			return nil
		},
	}, nil
}

type revokedErr struct{}

func (revokedErr) Error() string { return "certificate revoked" }

var errRevoked = revokedErr{}
