package latency

import (
	"crypto/tls"
	"net"
)

func tlsClient(c net.Conn, name string) *tls.Conn {
	return tls.Client(c, &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12})
}
