package server_test

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gateway"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

var agentBin string

func TestMain(m *testing.M) {
	// Rust-Testagent bauen (oder vorhandenes Binary über AGENT_BIN nutzen).
	agentBin = os.Getenv("AGENT_BIN")
	if agentBin == "" {
		cmd := exec.Command("cargo", "build", "--quiet")
		cmd.Dir = "../agent"
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Println("cargo build fehlgeschlagen:", err)
			os.Exit(1)
		}
		agentBin, _ = filepath.Abs("../agent/target/debug/daemonica-poc-agent")
	}
	os.Exit(m.Run())
}

// ---------------------------------------------------------------- Fehler-Proxy
// TCP-Passthrough wie ein Reverse Proxy im TLS-Passthrough-Modus. Kann alle
// Verbindungen kappen und neue Verbindungen ablehnen (simulierte Störung).

type proxy struct {
	ln      net.Listener
	target  string
	mu      sync.Mutex
	conns   []net.Conn
	blocked bool
}

func newProxy(t *testing.T, target string) *proxy {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{ln: ln, target: target}
	go p.loop()
	t.Cleanup(func() { ln.Close(); p.Cut() })
	return p
}

func (p *proxy) loop() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		blocked := p.blocked
		p.mu.Unlock()
		if blocked {
			c.Close()
			continue
		}
		up, err := net.Dial("tcp", p.target)
		if err != nil {
			c.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, c, up)
		p.mu.Unlock()
		go func() { io.Copy(up, c); up.Close() }()
		go func() { io.Copy(c, up); c.Close() }()
	}
}

func (p *proxy) Addr() string { return p.ln.Addr().String() }

func (p *proxy) Block(b bool) {
	p.mu.Lock()
	p.blocked = b
	p.mu.Unlock()
}

func (p *proxy) Cut() {
	p.mu.Lock()
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
	p.mu.Unlock()
}

// ---------------------------------------------------------------- Testumgebung

type env struct {
	ca        *pki.CA
	hub       *gateway.Hub
	enr       *gateway.Enroller
	tlsCfg    *tls.Config
	grpcProxy *proxy
	wsProxy   *proxy
	caFile    string
}

func startEnv(t *testing.T) *env {
	t.Helper()
	ca, err := pki.NewCA("DaemonicaRMM PoC CA")
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg, err := gateway.ServerTLS(ca, []string{"localhost", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	hub := gateway.NewHub(ca)
	hub.HeartbeatInterval = 500 * time.Millisecond
	enr := gateway.NewEnroller(ca)

	gl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := gateway.NewGRPCServer(hub, enr, tlsCfg)
	go gs.Serve(gl)
	t.Cleanup(gs.Stop)

	wl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ws := gateway.NewWSServer(gateway.NewWSHandler(hub, enr), tlsCfg)
	go ws.ServeTLS(wl, "", "")
	t.Cleanup(func() { ws.Close() })

	caFile := filepath.Join(t.TempDir(), "ca.der")
	if err := os.WriteFile(caFile, ca.Cert.Raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return &env{ca: ca, hub: hub, enr: enr, tlsCfg: tlsCfg,
		grpcProxy: newProxy(t, gl.Addr().String()), wsProxy: newProxy(t, wl.Addr().String()), caFile: caFile}
}

// waitHub wartet auf ein Hub-Ereignis.
func (e *env) waitHub(t *testing.T, d time.Duration, pred func(gateway.Event) bool) gateway.Event {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev := <-e.hub.Events:
			if pred(ev) {
				return ev
			}
		case <-timeout:
			t.Fatalf("hub event not seen within %s", d)
			return gateway.Event{}
		}
	}
}

// ---------------------------------------------------------------- Agent-Prozess

type agentProc struct {
	cmd    *exec.Cmd
	events chan map[string]any
	exited chan int
	state  string
	mu     sync.Mutex
	all    []map[string]any
}

func (e *env) runAgent(t *testing.T, state string, args ...string) *agentProc {
	t.Helper()
	base := []string{"--grpc", e.grpcProxy.Addr(), "--ws", e.wsProxy.Addr(), "--server-name", "localhost",
		"--ca", e.caFile, "--state", state, "--backoff-base-ms", "100", "--backoff-max-ms", "1600"}
	cmd := exec.Command(agentBin, append(base, args...)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	a := &agentProc{cmd: cmd, events: make(chan map[string]any, 1000), exited: make(chan int, 1), state: state}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				a.mu.Lock()
				a.all = append(a.all, ev)
				a.mu.Unlock()
				a.events <- ev
			}
		}
		err := cmd.Wait()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		a.exited <- code
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return a
}

func (a *agentProc) waitFor(t *testing.T, d time.Duration, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	timeout := time.After(d)
	for {
		select {
		case ev := <-a.events:
			if pred(ev) {
				return ev
			}
		case <-timeout:
			a.mu.Lock()
			defer a.mu.Unlock()
			t.Fatalf("agent event not seen within %s; events so far: %v", d, a.all)
			return nil
		}
	}
}

func (a *agentProc) waitExit(t *testing.T, d time.Duration) int {
	t.Helper()
	select {
	case c := <-a.exited:
		return c
	case <-time.After(d):
		t.Fatalf("agent did not exit within %s", d)
		return -1
	}
}

func ev(kind string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["event"] == kind }
}

func evWith(kind, key, val string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["event"] == kind && m[key] == val }
}

func (a *agentProc) count(kind string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, e := range a.all {
		if e["event"] == kind {
			n++
		}
	}
	return n
}
