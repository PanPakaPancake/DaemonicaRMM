package remote_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pion/turn/v4"
	"github.com/pion/webrtc/v4"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/e-remote/relay"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/e-remote/rtc"
)

var (
	ivfPath string
	frames  *rtc.Frames
	loadBin string
)

const tenant = "aaaaaaaa-0000-4000-8000-000000000001"

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "poc-e")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	// Testbild: 1920x1080, 30 fps, VP8 ~2,5 Mbit/s (Stellvertreter für Bildschirminhalt).
	ivfPath = filepath.Join(dir, "screen.ivf")
	ff := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30",
		"-t", "10", "-c:v", "libvpx", "-b:v", "2500k", "-deadline", "realtime", "-cpu-used", "8", "-g", "60", ivfPath)
	ff.Stderr = os.Stderr
	if err := ff.Run(); err != nil {
		fmt.Println("ffmpeg (mit libvpx) wird für die Testdaten benötigt:", err)
		os.Exit(1)
	}
	if frames, err = rtc.LoadIVF(ivfPath); err != nil {
		panic(err)
	}
	loadBin = filepath.Join(dir, "relayload")
	b := exec.Command("go", "build", "-o", loadBin, "./cmd/relayload")
	b.Stdout, b.Stderr = os.Stdout, os.Stderr
	if err := b.Run(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func startRelay(t *testing.T) *relay.Server {
	t.Helper()
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	r, err := relay.Start("127.0.0.1:0", "127.0.0.1", secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// ---------------------------------------------------------------- Browser über den Relay

type viewerResult struct {
	IceState      string    `json:"iceState"`
	Failed        bool      `json:"failed"`
	RTTs          []float64 `json:"rtts"`
	FramesDecoded int       `json:"framesDecoded"`
	FramesDropped int       `json:"framesDropped"`
	FPS           float64   `json:"fps"`
	Width         int       `json:"width"`
	Height        int       `json:"height"`
	Bytes         int64     `json:"bytes"`
	PacketsLost   int       `json:"packetsLost"`
	Decoder       string    `json:"decoder"`
	LocalType     string    `json:"localType"`
	RemoteType    string    `json:"remoteType"`
	Elapsed       float64   `json:"elapsed"`
	Error         string    `json:"error"`
}

// runViewer startet einen Agent und öffnet die Viewer-Seite in Chromium.
// browserCreds bestimmt die Zugangsdaten des Browsers (ok, expired, wrong).
func runViewer(t *testing.T, r *relay.Server, browserCreds string, secs int) viewerResult {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node/Playwright nicht verfügbar")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	au, ap := r.Credentials(tenant, "s1-agent", time.Minute)
	agent, err := rtc.NewAgent(rtc.ICE(r.Addr, au, ap))
	if err != nil {
		t.Fatal(err)
	}
	defer agent.PC.Close()
	offer, err := rtc.Offer(ctx, agent.PC)
	if err != nil {
		t.Fatal(err)
	}

	html, err := os.ReadFile("browser/viewer.html")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan viewerResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /viewer", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(html)
	})
	mux.HandleFunc("GET /session", func(w http.ResponseWriter, _ *http.Request) {
		var u, p string
		switch browserCreds {
		case "expired":
			u, p = r.CredentialsExpiringAt(tenant, "s1-viewer", time.Now().Add(-time.Minute))
		case "wrong":
			u, _ = r.Credentials(tenant, "s1-viewer", time.Minute)
			p = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		default:
			u, p = r.Credentials(tenant, "s1-viewer", time.Minute)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"iceServers": []map[string]any{{"urls": []string{"turn:" + r.Addr + "?transport=udp"}, "username": u, "credential": p}},
			"offer":      offer,
		})
	})
	mux.HandleFunc("POST /answer", func(w http.ResponseWriter, req *http.Request) {
		var a struct{ SDP string }
		if json.NewDecoder(req.Body).Decode(&a) != nil {
			http.Error(w, "bad", 400)
			return
		}
		if err := agent.PC.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: a.SDP}); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		go agent.Stream(ctx, frames)
	})
	mux.HandleFunc("POST /result", func(_ http.ResponseWriter, req *http.Request) {
		var v viewerResult
		_ = json.NewDecoder(req.Body).Decode(&v)
		select {
		case results <- v:
		default:
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	url := fmt.Sprintf("http://%s/viewer?secs=%d", ln.Addr(), secs)
	node := exec.Command("node", "browser/run.cjs", url, strconv.Itoa((secs+20)*1000))
	node.Stderr = os.Stderr
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = node.Process.Kill(); _ = node.Wait() }()
	select {
	case v := <-results:
		return v
	case <-time.After(time.Duration(secs+30) * time.Second):
		t.Fatal("no result from browser")
		return viewerResult{}
	}
}

func pct(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	return s[int(float64(len(s)-1)*p)]
}

func TestBrowserViewerRelayOnly(t *testing.T) {
	r := startRelay(t)
	secs := 10
	v := runViewer(t, r, "ok", secs)
	if v.Error != "" {
		t.Fatalf("browser error: %s", v.Error)
	}
	t.Logf("\n| Messgröße | Wert |\n| --- | --- |\n"+
		"| ICE-Zustand / gewähltes Kandidatenpaar | %s / lokal %s, entfernt %s |\n"+
		"| Auflösung, Decoder | %dx%d, %s |\n"+
		"| Dekodierte Bilder in %.1f s (fps laut Browser) | %d (%.1f), verworfen %d |\n"+
		"| Empfangene Bitrate | %.2f Mbit/s |\n"+
		"| Verlorene Pakete | %d |\n"+
		"| Eingabe-RTT über Datenkanal (p50 / p95 / max, n) | %.1f / %.1f / %.1f ms, %d |",
		v.IceState, v.LocalType, v.RemoteType, v.Width, v.Height, v.Decoder, v.Elapsed, v.FramesDecoded, v.FPS,
		v.FramesDropped, float64(v.Bytes)*8/v.Elapsed/1e6, v.PacketsLost, pct(v.RTTs, .5), pct(v.RTTs, .95), pct(v.RTTs, 1), len(v.RTTs))
	if v.LocalType != "relay" || v.RemoteType != "relay" {
		t.Fatalf("selected pair is not relay-only: %s/%s", v.LocalType, v.RemoteType)
	}
	if v.Width != 1920 || v.Height != 1080 {
		t.Fatalf("resolution %dx%d", v.Width, v.Height)
	}
	if v.FramesDecoded < secs*30*7/10 {
		t.Fatalf("only %d frames decoded in %ds", v.FramesDecoded, secs)
	}
	if len(v.RTTs) < secs*10 {
		t.Fatalf("too few input round trips: %d", len(v.RTTs))
	}
}

func TestBrowserRejectedCredentials(t *testing.T) {
	for _, c := range []string{"expired", "wrong"} {
		t.Run(c, func(t *testing.T) {
			r := startRelay(t)
			v := runViewer(t, r, c, 8)
			if v.FramesDecoded != 0 || v.IceState == "connected" || v.IceState == "completed" {
				t.Fatalf("browser with %s credentials connected: %+v", c, v)
			}
			// Abgelaufen: Relay lehnt im AuthHandler ab. Falsches Passwort: Relay lehnt
			// über die fehlerhafte MESSAGE-INTEGRITY ab (zählt nicht als AuthFail).
			if c == "expired" && r.AuthFail.Load() == 0 {
				t.Fatal("relay recorded no auth failure")
			}
			t.Logf("ICE-Zustand: %q, Anmeldefehler am Relay: %d", v.IceState, r.AuthFail.Load())
		})
	}
}

// ---------------------------------------------------------------- Weiterleitungs-Richtlinie

func TestRelayRefusesInternalTargets(t *testing.T) {
	r := startRelay(t)
	for _, c := range []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true}, // eigener Relay (Relay-zu-Relay)
		{"127.0.0.2", false}, {"10.0.0.1", false}, {"192.168.1.10", false}, {"172.16.5.5", false},
		{"169.254.169.254", false}, {"100.64.0.1", false}, {"0.0.0.0", false}, {"::1", false}, {"fd00::1", false},
		{"8.8.8.8", true}, {"2001:4860:4860::8888", true},
	} {
		if got := r.Allowed(netip.MustParseAddr(c.ip)); got != c.want {
			t.Errorf("Allowed(%s) = %v, want %v", c.ip, got, c.want)
		}
	}

	// Ende-zu-Ende über das TURN-Protokoll: CreatePermission zu einer internen Adresse.
	u, p := r.Credentials(tenant, "probe", time.Minute)
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cl, err := turn.NewClient(&turn.ClientConfig{TURNServerAddr: r.Addr, Username: u, Password: p, Realm: relay.Realm, Conn: conn})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.Listen(); err != nil {
		t.Fatal(err)
	}
	rc, err := cl.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	for _, target := range []string{"169.254.169.254:80", "10.0.0.1:53", "127.0.0.2:5432"} {
		addr, _ := net.ResolveUDPAddr("udp4", target)
		if _, err := rc.WriteTo([]byte("x"), addr); err == nil {
			t.Errorf("relay accepted permission for %s", target)
		}
	}
	if r.Denied.Load() < 3 {
		t.Fatalf("denied=%d", r.Denied.Load())
	}

	// Ohne gültige Zugangsdaten keine Zuweisung.
	conn2, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	bad, _ := turn.NewClient(&turn.ClientConfig{TURNServerAddr: r.Addr, Username: u, Password: "wrong", Realm: relay.Realm, Conn: conn2})
	defer bad.Close()
	_ = bad.Listen()
	if _, err := bad.Allocate(); err == nil {
		t.Fatal("allocation with wrong password succeeded")
	}
}

func TestCredentialTTLIsCapped(t *testing.T) {
	r := startRelay(t)
	u, _ := r.Credentials(tenant, "s", 30*24*time.Hour)
	exp, _ := strconv.ParseInt(strings.SplitN(u, ":", 2)[0], 10, 64)
	if time.Until(time.Unix(exp, 0)) > relay.MaxTTL+time.Minute {
		t.Fatalf("credential valid until %v", time.Unix(exp, 0))
	}
}

// ---------------------------------------------------------------- Relay-Last

func cpuSelf() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func TestRelayLoad(t *testing.T) {
	counts := []int{5}
	if s := os.Getenv("POC_E_SESSIONS"); s != "" {
		counts = nil
		for f := range strings.SplitSeq(s, ",") {
			if n, err := strconv.Atoi(f); err == nil && n > 0 {
				counts = append(counts, n)
			}
		}
	}
	var mu sync.Mutex
	var rows []string
	for _, n := range counts {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			r := startRelay(t)
			var lines []string
			for i := range n {
				for _, side := range []string{"agent", "viewer"} {
					u, p := r.Credentials(tenant, fmt.Sprintf("s%d-%s", i, side), 10*time.Minute)
					lines = append(lines, u+" "+p)
				}
			}
			cf := filepath.Join(t.TempDir(), "creds.txt")
			if err := os.WriteFile(cf, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(loadBin, "--turn", r.Addr, "--creds", cf, "--ivf", ivfPath, "--duration", "10s")
			cmd.Stderr = os.Stderr
			cpu0 := cpuSelf()
			w0 := time.Now()
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			wall := time.Since(w0)
			relayCPU := cpuSelf() - cpu0
			var res struct {
				Sessions, Connected, Errors int
				Bytes, Packets, Lost        int64
				Seconds                     float64
			}
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			mbps := float64(res.Bytes) * 8 / res.Seconds / 1e6
			loss := float64(res.Lost) / float64(res.Packets+res.Lost) * 100
			row := fmt.Sprintf("| %d | %d | %.1f Mbit/s (%.2f je Sitzung) | %.2f %% | %.2f Kerne (Mittel über %s inkl. Aufbau) |",
				n, res.Connected, mbps, mbps/float64(n), loss, relayCPU.Seconds()/wall.Seconds(), wall.Round(time.Second))
			mu.Lock()
			rows = append(rows, row)
			mu.Unlock()
			if res.Connected != n || res.Errors != 0 {
				t.Fatalf("connected %d of %d, errors %d", res.Connected, n, res.Errors)
			}
		})
	}
	t.Logf("\nCPU-Kerne gesamt: %d\n\n| Sitzungen | verbunden | Nutzdaten am Viewer | RTP-Verlust | Relay-CPU |\n| --- | --- | --- | --- | --- |\n%s",
		runtime.NumCPU(), strings.Join(rows, "\n"))
}
