// loadsim simuliert viele Agents in einem Prozess (PoC F). Jeder simulierte Agent
// hat eine eigene TCP/TLS-Verbindung, ein eigenes Gerätezertifikat (per
// Enrollment mit Einmal-Token) und verhält sich protokollgleich zum Rust-Agent
// aus PoC B: Hello, Heartbeats, Befehl -> Ergebnis, Wiederverbindung mit
// exponentiellem Backoff und Full Jitter.
//
// Ausgabe: alle 500 ms eine JSON-Zeile mit Zählern auf stdout.
// PoC-Code, kein Produktcode.
package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"math/big"
	mrand "math/rand/v2"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
)

type counters struct {
	Enrolled, EnrollFailed, Connected, Sessions, Disconnects, ConnectFailed, Commands, Heartbeats atomic.Int64
}

var c counters

type cfg struct {
	addr, serverName string
	roots            *x509.CertPool
	base, max        time.Duration
	ramp             time.Duration
}

func main() {
	addr := flag.String("addr", "", "gRPC-Adresse des Gateways")
	caFile := flag.String("ca", "", "CA-Zertifikat (DER)")
	tokens := flag.String("tokens", "", "Datei mit einem Enrollment-Token pro Zeile")
	serverName := flag.String("server-name", "localhost", "TLS-Servername")
	base := flag.Duration("backoff-base", 500*time.Millisecond, "Backoff-Basis")
	max := flag.Duration("backoff-max", 30*time.Second, "Backoff-Obergrenze")
	ramp := flag.Duration("ramp", 0, "Startzeitpunkte gleichmäßig über diese Dauer verteilen (0 = alle gleichzeitig)")
	enrollPar := flag.Int("enroll-concurrency", 100, "gleichzeitige Enrollments")
	flag.Parse()

	caDER, err := os.ReadFile(*caFile)
	if err != nil {
		fail(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		fail(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	raw, err := os.ReadFile(*tokens)
	if err != nil {
		fail(err)
	}
	toks := strings.Fields(string(raw))
	conf := cfg{addr: *addr, serverName: *serverName, roots: roots, base: *base, max: *max, ramp: *ramp}

	ctx, cancel := context.WithCancel(context.Background())
	// Beenden, sobald stdin geschlossen wird (Testprozess endet).
	go func() {
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		cancel()
	}()
	go report(ctx)

	// Phase 1: Enrollment (begrenzt parallel).
	certs := make([]tls.Certificate, len(toks))
	sem := make(chan struct{}, *enrollPar)
	var wg sync.WaitGroup
	for i, tok := range toks {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			cert, err := enroll(ctx, conf, tok)
			if err != nil {
				c.EnrollFailed.Add(1)
				return
			}
			certs[i] = cert
			c.Enrolled.Add(1)
		}()
	}
	wg.Wait()

	// Phase 2: Sitzungen, gleichzeitig oder über ramp verteilt.
	for i := range certs {
		if certs[i].Certificate == nil {
			continue
		}
		var delay time.Duration
		if conf.ramp > 0 {
			delay = time.Duration(int64(conf.ramp) * int64(i) / int64(len(certs)))
		}
		go agent(ctx, conf, certs[i], delay)
	}
	<-ctx.Done()
	time.Sleep(600 * time.Millisecond) // letzte Zählerzeile
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "loadsim:", err)
	os.Exit(2)
}

func report(ctx context.Context) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	enc := json.NewEncoder(os.Stdout)
	for {
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		_ = enc.Encode(map[string]int64{
			"enrolled": c.Enrolled.Load(), "enroll_failed": c.EnrollFailed.Load(),
			"connected": c.Connected.Load(), "sessions": c.Sessions.Load(),
			"disconnects": c.Disconnects.Load(), "connect_failed": c.ConnectFailed.Load(),
			"commands": c.Commands.Load(), "heartbeats": c.Heartbeats.Load(),
		})
		if ctx.Err() != nil {
			return
		}
	}
}

func enroll(ctx context.Context, conf cfg, token string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	creds := credentials.NewTLS(&tls.Config{RootCAs: conf.roots, ServerName: conf.serverName, MinVersion: tls.VersionTLS13})
	cc, err := grpc.NewClient(conf.addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		return tls.Certificate{}, err
	}
	defer cc.Close()
	var resp *pb.EnrollResponse
	for attempt := 0; attempt < 5; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		resp, err = pb.NewEnrollmentServiceClient(cc).Enroll(cctx, &pb.EnrollRequest{Token: token, CsrDer: csr})
		cancel()
		if err == nil || strings.Contains(err.Error(), "PermissionDenied") {
			break
		}
		time.Sleep(backoff(conf, attempt))
	}
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{resp.GetCertificateDer()}, PrivateKey: key}, nil
}

func backoff(conf cfg, attempt int) time.Duration {
	ceil := conf.base << min(attempt, 20)
	if ceil > conf.max || ceil <= 0 {
		ceil = conf.max
	}
	return time.Duration(mrand.Int64N(int64(ceil) + 1)) // Full Jitter
}

func agent(ctx context.Context, conf cfg, cert tls.Certificate, delay time.Duration) {
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		return
	}
	creds := credentials.NewTLS(&tls.Config{RootCAs: conf.roots, ServerName: conf.serverName,
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}})
	attempt := 0
	for ctx.Err() == nil {
		ok := session(ctx, conf, creds)
		if ctx.Err() != nil {
			return
		}
		if ok {
			attempt = 0
		}
		select {
		case <-time.After(backoff(conf, attempt)):
		case <-ctx.Done():
			return
		}
		attempt++
	}
}

// session liefert true, wenn ein Welcome empfangen wurde.
func session(ctx context.Context, conf cfg, creds credentials.TransportCredentials) bool {
	cc, err := grpc.NewClient(conf.addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		c.ConnectFailed.Add(1)
		return false
	}
	defer cc.Close()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := pb.NewAgentGatewayServiceClient(cc).Session(sctx)
	if err != nil {
		c.ConnectFailed.Add(1)
		return false
	}
	var mu sync.Mutex // gRPC-Streams: ein Schreiber zur Zeit
	send := func(m *pb.AgentMessage) error {
		mu.Lock()
		defer mu.Unlock()
		return st.Send(m)
	}
	if err := send(&pb.AgentMessage{MessageId: id(), Body: &pb.AgentMessage_Hello{Hello: &pb.Hello{
		Protocol: &pb.ProtocolVersion{Major: 1}, AgentVersion: "loadsim", Capabilities: []string{"command.echo"}}}}); err != nil {
		c.ConnectFailed.Add(1)
		return false
	}
	first, err := st.Recv()
	if err != nil || first.GetWelcome() == nil {
		c.ConnectFailed.Add(1)
		return false
	}
	c.Connected.Add(1)
	c.Sessions.Add(1)
	defer c.Connected.Add(-1)
	defer c.Disconnects.Add(1)

	hb := time.Duration(first.GetWelcome().GetHeartbeatIntervalMs()) * time.Millisecond
	go func() {
		// Erster Heartbeat zufällig versetzt, damit nicht alle Agents im Gleichtakt senden.
		t := time.NewTimer(time.Duration(mrand.Int64N(int64(hb) + 1)))
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
			}
			if send(&pb.AgentMessage{MessageId: id(), Body: &pb.AgentMessage_Heartbeat{Heartbeat: &pb.Heartbeat{SentUnixMs: time.Now().UnixMilli()}}}) != nil {
				cancel()
				return
			}
			c.Heartbeats.Add(1)
			t.Reset(hb)
		}
	}()
	for {
		m, err := st.Recv()
		if err != nil {
			return true
		}
		switch b := m.Body.(type) {
		case *pb.ServerMessage_Command:
			c.Commands.Add(1)
			if send(&pb.AgentMessage{MessageId: id(), Body: &pb.AgentMessage_CommandResult{CommandResult: &pb.CommandResult{
				CommandId: b.Command.GetId(), Success: true, Output: b.Command.GetPayload()}}}) != nil {
				return true
			}
		case *pb.ServerMessage_Error:
			return true
		}
	}
}

func id() string {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	return fmt.Sprintf("%032x", n)
}
