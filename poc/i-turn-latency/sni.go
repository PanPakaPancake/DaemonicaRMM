package latency

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"syscall"
	"time"
)

// SNIRouter steht für den Reverse Proxy auf Port 443 (E-03, E-09). Er liest nur den
// Servernamen aus dem TLS-ClientHello und reicht die Verbindung unverändert an das
// passende Ziel weiter. TLS wird nicht ausgepackt. Im Produkt übernimmt das ein
// freier Proxy (z. B. HAProxy, Nginx stream, Caddy-L4, Traefik TCP).
type SNIRouter struct {
	ln     net.Listener
	routes map[string]string
	// BackendReadBuffer begrenzt den Empfangspuffer zum Backend. Sonst sammelt sich vor
	// einer langsamen Client-Verbindung ein großer Puffer an (Kernel-Autotuning bis
	// mehrere MB), und das Bild läuft Sekunden hinterher. 0 = Standard.
	BackendReadBuffer int
}

func StartSNIRouter(listen string, routes map[string]string) (*SNIRouter, error) {
	return StartSNIRouterOpts(listen, routes, 0)
}

func StartSNIRouterOpts(listen string, routes map[string]string, backendReadBuffer int) (*SNIRouter, error) {
	ln, err := net.Listen("tcp4", listen)
	if err != nil {
		return nil, err
	}
	r := &SNIRouter{ln: ln, routes: routes, BackendReadBuffer: backendReadBuffer}
	go r.serve()
	return r, nil
}

func (r *SNIRouter) Close() error { return r.ln.Close() }

func (r *SNIRouter) serve() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		go r.handle(c)
	}
}

var errPeekDone = errors.New("sni gelesen")

func (r *SNIRouter) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var buf bytes.Buffer
	var sni string
	// Trick: tls.Server liest den ClientHello und ruft GetConfigForClient auf; dort
	// merken wir uns den Namen und brechen ab. Alles Gelesene steht in buf.
	_ = tls.Server(readOnly{io.TeeReader(c, &buf)}, &tls.Config{
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			sni = h.ServerName
			return nil, errPeekDone
		},
	}).Handshake()
	backend, ok := r.routes[sni]
	if !ok {
		return // unbekannter Name: Verbindung schließen
	}
	_ = c.SetReadDeadline(time.Time{})
	d := net.Dialer{}
	if r.BackendReadBuffer > 0 {
		n := r.BackendReadBuffer
		d.Control = func(_, _ string, rc syscall.RawConn) error {
			var serr error
			err := rc.Control(func(fd uintptr) {
				serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, n)
			})
			if err != nil {
				return err
			}
			return serr
		}
	}
	b, err := d.Dial("tcp4", backend)
	if err != nil {
		return
	}
	defer b.Close()
	if _, err := b.Write(buf.Bytes()); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(b, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, b); done <- struct{}{} }()
	<-done
}

// readOnly verhindert, dass tls.Server beim Abbruch eine Alert-Nachricht an den Client schreibt.
type readOnly struct{ r io.Reader }

func (c readOnly) Read(p []byte) (int, error)     { return c.r.Read(p) }
func (readOnly) Write(p []byte) (int, error)      { return 0, io.ErrClosedPipe }
func (readOnly) Close() error                     { return nil }
func (readOnly) LocalAddr() net.Addr              { return nil }
func (readOnly) RemoteAddr() net.Addr             { return nil }
func (readOnly) SetDeadline(time.Time) error      { return nil }
func (readOnly) SetReadDeadline(time.Time) error  { return nil }
func (readOnly) SetWriteDeadline(time.Time) error { return nil }
