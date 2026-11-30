package server_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gateway"
	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

const tenant = "aaaaaaaa-0000-4000-8000-000000000001"

// enrolledAgent startet einen Agent mit frischem Token und wartet auf die erste Verbindung.
func enrolledAgent(t *testing.T, e *env, transport string, extra ...string) (*agentProc, string) {
	t.Helper()
	tok := e.enr.NewToken(tenant, time.Minute)
	state := t.TempDir()
	a := e.runAgent(t, state, append([]string{"--token", tok, "--transport", transport}, extra...)...)
	enrolled := a.waitFor(t, 15*time.Second, ev("enrolled"))
	device := enrolled["device"].(string)
	a.waitFor(t, 15*time.Second, ev("connected"))
	return a, device
}

// ---------------------------------------------------------------- Contract-Suite
// Identische Szenarien über beide Transporte (ADR-0008, R-020).

func TestContract(t *testing.T) {
	for _, transport := range []string{"grpc", "ws"} {
		t.Run(transport, func(t *testing.T) {
			e := startEnv(t)
			a, device := enrolledAgent(t, e, transport, "--claimed-device", "ffffffff-spoofed")

			t.Run("identity comes from certificate, not from hello", func(t *testing.T) {
				conn := e.waitHub(t, 5*time.Second, func(ev gateway.Event) bool { return ev.Kind == "connected" })
				if conn.Device != device || conn.Transport != transport {
					t.Fatalf("hub saw device=%q transport=%q, want %q/%q", conn.Device, conn.Transport, device, transport)
				}
				if conn.Detail != "ffffffff-spoofed" {
					t.Fatalf("claimed id should be visible only as detail, got %q", conn.Detail)
				}
			})

			t.Run("command delivered, executed once, acknowledged", func(t *testing.T) {
				id := e.hub.Enqueue(device, "echo", []byte("hello"))
				a.waitFor(t, 5*time.Second, evWith("executed", "id", id))
				a.waitFor(t, 5*time.Second, evWith("acked", "id", id))
				d, r, acked := e.hub.CommandStats(device, id)
				if d != 1 || r != 1 || !acked {
					t.Fatalf("deliveries=%d results=%d acked=%v", d, r, acked)
				}
			})

			t.Run("heartbeats keep idle session alive", func(t *testing.T) {
				time.Sleep(4 * e.hub.HeartbeatInterval) // > 3 Intervalle ohne Befehle
				id := e.hub.Enqueue(device, "echo", []byte("still there"))
				a.waitFor(t, 5*time.Second, evWith("executed", "id", id))
				if n := a.count("disconnected"); n != 0 {
					t.Fatalf("session dropped %d times while idle", n)
				}
			})

			t.Run("lost ack leads to redelivery without second execution", func(t *testing.T) {
				e.hub.DropResultsForTest.Store(true)
				id := e.hub.Enqueue(device, "echo", []byte("once"))
				a.waitFor(t, 5*time.Second, evWith("executed", "id", id))
				time.Sleep(200 * time.Millisecond)
				e.hub.DropResultsForTest.Store(false)
				e.grpcProxy.Cut()
				e.wsProxy.Cut()
				a.waitFor(t, 10*time.Second, evWith("dedup", "id", id))
				a.waitFor(t, 5*time.Second, evWith("acked", "id", id))
				d, r, acked := e.hub.CommandStats(device, id)
				if d != 2 || r != 1 || !acked {
					t.Fatalf("deliveries=%d results=%d acked=%v", d, r, acked)
				}
				if n := countExecuted(a, id); n != 1 {
					t.Fatalf("executed %d times", n)
				}
			})

			t.Run("expired command is not executed by the agent", func(t *testing.T) {
				id := e.hub.EnqueueExpiring(device, "echo", []byte("too late"), time.Now().Add(-time.Second))
				a.waitFor(t, 5*time.Second, evWith("rejected_expired", "id", id))
				a.waitFor(t, 5*time.Second, evWith("acked", "id", id))
				if n := countExecuted(a, id); n != 0 {
					t.Fatalf("expired command executed %d times", n)
				}
			})

			t.Run("incompatible protocol is rejected in a controlled way", func(t *testing.T) {
				tok := e.enr.NewToken(tenant, time.Minute)
				b := e.runAgent(t, t.TempDir(), "--token", tok, "--transport", transport, "--protocol-major", "2")
				f := b.waitFor(t, 10*time.Second, ev("fatal"))
				if !strings.Contains(f["reason"].(string), "IncompatibleProtocol") {
					t.Fatalf("unexpected fatal reason %v", f)
				}
				if code := b.waitExit(t, 5*time.Second); code != 4 {
					t.Fatalf("exit code %d", code)
				}
			})
		})
	}
}

func countExecuted(a *agentProc, id string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, e := range a.all {
		if e["event"] == "executed" && e["id"] == id {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------- Ausfall und Wiederverbindung

func TestReconnectAfterOutage(t *testing.T) {
	for _, transport := range []string{"grpc", "ws"} {
		t.Run(transport, func(t *testing.T) {
			e := startEnv(t)
			a, device := enrolledAgent(t, e, transport)
			p := e.grpcProxy
			if transport == "ws" {
				p = e.wsProxy
			}
			// 10 s Ausfall: bestehende Verbindungen gekappt, neue abgewiesen.
			p.Block(true)
			p.Cut()
			a.waitFor(t, 5*time.Second, ev("disconnected"))
			id := e.hub.Enqueue(device, "echo", []byte("queued during outage"))
			time.Sleep(10 * time.Second)

			// Backoff wächst exponentiell bis zur Obergrenze, Wartezeiten sind gestreut.
			var caps []float64
			var waits []float64
			a.mu.Lock()
			for _, ev := range a.all {
				if ev["event"] == "backoff" {
					caps = append(caps, ev["cap_ms"].(float64))
					waits = append(waits, ev["ms"].(float64))
				}
			}
			a.mu.Unlock()
			if len(caps) < 4 {
				t.Fatalf("expected several backoff rounds, got %v", caps)
			}
			for i := 1; i < len(caps); i++ {
				if caps[i] < caps[i-1] {
					t.Fatalf("backoff cap decreased: %v", caps)
				}
			}
			if caps[len(caps)-1] != 1600 {
				t.Fatalf("backoff should reach configured max 1600 ms: %v", caps)
			}
			for i, w := range waits {
				if w > caps[i] {
					t.Fatalf("wait %v exceeds cap %v", w, caps[i])
				}
			}
			t.Logf("Backoff-Obergrenzen: %v; tatsächliche Wartezeiten (Jitter): %v", caps, waits)

			p.Block(false)
			a.waitFor(t, 5*time.Second, evWith("connected", "transport", transport))
			a.waitFor(t, 5*time.Second, evWith("executed", "id", id))
			a.waitFor(t, 5*time.Second, evWith("acked", "id", id))
			if n := countExecuted(a, id); n != 1 {
				t.Fatalf("executed %d times", n)
			}
		})
	}
}

// ---------------------------------------------------------------- Fallback

func TestFallbackToWebSocketAndBackToGRPC(t *testing.T) {
	e := startEnv(t)
	e.grpcProxy.Block(true) // HTTP/2-Port nicht erreichbar (z. B. Firewall/Proxy)
	tok := e.enr.NewToken(tenant, time.Minute)
	a := e.runAgent(t, t.TempDir(), "--token", tok, "--transport", "auto", "--probe-secs", "3")
	a.waitFor(t, 15*time.Second, ev("enroll_fallback"))
	enrolled := a.waitFor(t, 15*time.Second, ev("enrolled"))
	device := enrolled["device"].(string)
	a.waitFor(t, 15*time.Second, evWith("fallback", "to", "ws"))
	a.waitFor(t, 10*time.Second, evWith("connected", "transport", "ws"))
	id1 := e.hub.Enqueue(device, "echo", []byte("via ws"))
	a.waitFor(t, 5*time.Second, func(m map[string]any) bool {
		return m["event"] == "executed" && m["id"] == id1 && m["transport"] == "ws"
	})

	e.grpcProxy.Block(false)
	a.waitFor(t, 10*time.Second, ev("probe_grpc"))
	a.waitFor(t, 10*time.Second, evWith("connected", "transport", "grpc"))
	id2 := e.hub.Enqueue(device, "echo", []byte("via grpc"))
	a.waitFor(t, 5*time.Second, func(m map[string]any) bool {
		return m["event"] == "executed" && m["id"] == id2 && m["transport"] == "grpc"
	})
}

// ---------------------------------------------------------------- Authentifizierung

func TestUnauthenticatedClientsAreRejected(t *testing.T) {
	e := startEnv(t)
	pool := x509.NewCertPool()
	pool.AddCert(e.ca.Cert)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	grpcSession := func(certs []tls.Certificate) error {
		creds := credentials.NewTLS(&tls.Config{RootCAs: pool, ServerName: "localhost", Certificates: certs, MinVersion: tls.VersionTLS13})
		cc, err := grpc.NewClient(e.grpcProxy.Addr(), grpc.WithTransportCredentials(creds))
		if err != nil {
			return err
		}
		defer cc.Close()
		st, err := pb.NewAgentGatewayServiceClient(cc).Session(ctx)
		if err != nil {
			return err
		}
		if err := st.Send(&pb.AgentMessage{Body: &pb.AgentMessage_Hello{Hello: &pb.Hello{Protocol: &pb.ProtocolVersion{Major: 1}}}}); err != nil {
			return err
		}
		m, err := st.Recv()
		if err != nil {
			return err
		}
		if m.GetWelcome() != nil {
			return nil // angenommen
		}
		return errFromServer(m)
	}
	wsDial := func(certs []tls.Certificate) error {
		hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost", Certificates: certs, MinVersion: tls.VersionTLS13}}}
		c, _, err := websocket.Dial(ctx, "https://"+e.wsProxy.Addr()+"/v1/agent", &websocket.DialOptions{HTTPClient: hc})
		if err == nil {
			c.CloseNow()
		}
		return err
	}

	t.Run("no client certificate", func(t *testing.T) {
		if err := grpcSession(nil); err == nil || !strings.Contains(err.Error(), "Unauthenticated") {
			t.Fatalf("grpc without cert: %v", err)
		}
		if err := wsDial(nil); err == nil {
			t.Fatal("ws without cert accepted")
		}
	})

	t.Run("certificate from foreign CA", func(t *testing.T) {
		foreign := selfSignedClient(t)
		if err := grpcSession([]tls.Certificate{foreign}); err == nil {
			t.Fatal("grpc with foreign cert accepted")
		}
		if err := wsDial([]tls.Certificate{foreign}); err == nil {
			t.Fatal("ws with foreign cert accepted")
		}
	})

	t.Run("revoked certificate ends session and is refused afterwards", func(t *testing.T) {
		a, _ := enrolledAgent(t, e, "grpc")
		cert := loadAgentCert(t, a.state)
		ident, err := pki.IdentityFrom(cert.Leaf)
		if err != nil {
			t.Fatal(err)
		}
		// Gültiges Zertifikat funktioniert zunächst auch für einen fremden Client (Kontrolle).
		e.hub.Revoke(ident.Serial)
		f := a.waitFor(t, 5*time.Second, ev("fatal"))
		if !strings.Contains(f["reason"].(string), "Revoked") {
			t.Fatalf("unexpected fatal %v", f)
		}
		if err := grpcSession([]tls.Certificate{cert}); err == nil {
			t.Fatal("revoked cert accepted on grpc")
		}
		if err := wsDial([]tls.Certificate{cert}); err == nil {
			t.Fatal("revoked cert accepted on ws")
		}
	})
}

func errFromServer(m *pb.ServerMessage) error {
	if e := m.GetError(); e != nil {
		return &serverErr{e.GetCode().String()}
	}
	return &serverErr{"unexpected message"}
}

type serverErr struct{ s string }

func (e *serverErr) Error() string { return e.s }

func loadAgentCert(t *testing.T, state string) tls.Certificate {
	t.Helper()
	certDER, err := os.ReadFile(filepath.Join(state, "cert.der"))
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := os.ReadFile(filepath.Join(state, "key.der"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{certDER}, PrivateKey: key, Leaf: leaf}
}

func selfSignedClient(t *testing.T) tls.Certificate {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "evil"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

// ---------------------------------------------------------------- Enrollment

func TestEnrollmentTokens(t *testing.T) {
	e := startEnv(t)
	t.Run("token can be used only once", func(t *testing.T) {
		tok := e.enr.NewToken(tenant, time.Minute)
		a := e.runAgent(t, t.TempDir(), "--token", tok, "--transport", "grpc")
		a.waitFor(t, 10*time.Second, ev("enrolled"))
		b := e.runAgent(t, t.TempDir(), "--token", tok, "--transport", "grpc")
		b.waitFor(t, 10*time.Second, ev("enroll_failed"))
		if code := b.waitExit(t, 5*time.Second); code != 3 {
			t.Fatalf("exit code %d", code)
		}
	})
	t.Run("expired token is rejected", func(t *testing.T) {
		tok := e.enr.NewToken(tenant, time.Millisecond)
		time.Sleep(10 * time.Millisecond)
		b := e.runAgent(t, t.TempDir(), "--token", tok, "--transport", "ws")
		b.waitFor(t, 10*time.Second, ev("enroll_failed"))
	})
	t.Run("server assigns identity; csr subject is ignored", func(t *testing.T) {
		a, device := enrolledAgent(t, e, "grpc")
		cert := loadAgentCert(t, a.state)
		ident, err := pki.IdentityFrom(cert.Leaf)
		if err != nil {
			t.Fatal(err)
		}
		if ident.Tenant != tenant || ident.Device != device {
			t.Fatalf("cert identity %+v, want tenant %s device %s", ident, tenant, device)
		}
		if d := cert.Leaf.NotAfter.Sub(cert.Leaf.NotBefore); d < 89*24*time.Hour || d > 91*24*time.Hour {
			t.Fatalf("validity %s, want ~90 days", d)
		}
	})
}
