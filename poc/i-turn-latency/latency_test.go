package latency

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media/ivfreader"
)

// Profile je Teilstrecke und Richtung. Ende-zu-Ende (Gerät → Relay → Techniker)
// addieren sich zwei Teilstrecken: Verzögerung ×2, Verlust ungefähr ×2.
var profiles = []Profile{
	{Name: "sauber"},
	{Name: "gut", Delay: 10 * time.Millisecond, Jitter: 2 * time.Millisecond, Loss: 0.001},
	{Name: "mittel", Delay: 25 * time.Millisecond, Jitter: 10 * time.Millisecond, Loss: 0.01},
	{Name: "schlecht", Delay: 50 * time.Millisecond, Jitter: 20 * time.Millisecond, Loss: 0.03},
	{Name: "sehr schlecht", Delay: 100 * time.Millisecond, Jitter: 40 * time.Millisecond, Loss: 0.05},
}

var bitrates = map[string][][]byte{}

// Bitraten-Stufen: Beschriftung, Auflösung, Zielrate für libvpx.
var bitrateOrder = []string{"2.5M", "1M", "0.5M"}

var bitrateSpec = map[string][2]string{
	"2.5M": {"1920x1080", "2500k"},
	"1M":   {"1920x1080", "1000k"},
	"0.5M": {"1280x720", "450k"},
}

func TestMain(m *testing.M) {
	if os.Geteuid() != 0 {
		fmt.Println("SKIP: braucht root in eigenem Netz-Namespace, siehe run.sh")
		os.Exit(0)
	}
	if ips, err := net.LookupHost(TURNHost); err != nil || len(ips) == 0 || ips[0] != ServerIP || os.Getenv("POC_I_CA") == "" {
		fmt.Println("SKIP: bitte über run.sh starten (Namespaces, Relay, Test-CA)")
		os.Exit(0)
	}
	// pion/ice prüft das Relay-Zertifikat gegen die Systemwurzeln; hier gilt nur die Test-CA.
	if err := os.Setenv("SSL_CERT_FILE", os.Getenv("POC_I_CA")); err != nil {
		panic(err)
	}
	dir, err := os.MkdirTemp("", "poc-i-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	// Testbild wie PoC E: 1080p, 30 fps, VP8; drei Bitraten (ein Encoder mit
	// Staukontrolle würde bei schlechter Leitung ebenfalls heruntergehen).
	for _, br := range bitrateOrder {
		ivf := filepath.Join(dir, "screen-"+br+".ivf")
		spec := bitrateSpec[br]
		ff := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size="+spec[0]+":rate=30",
			"-t", "10", "-c:v", "libvpx", "-b:v", spec[1], "-deadline", "realtime", "-cpu-used", "8", "-g", "60", ivf)
		ff.Stderr = os.Stderr
		if err := ff.Run(); err != nil {
			fmt.Println("ffmpeg mit libvpx wird für die Testdaten benötigt:", err)
			os.Exit(1)
		}
		f, err := os.Open(ivf)
		if err != nil {
			panic(err)
		}
		r, _, err := ivfreader.NewWith(f)
		if err != nil {
			panic(err)
		}
		var frames [][]byte
		total := 0
		for {
			fr, _, err := r.ParseNextFrame()
			if err != nil {
				break
			}
			frames = append(frames, fr)
			total += len(fr)
		}
		f.Close()
		bitrates[br] = frames
		fmt.Printf("Testbild %s (%s): %d Bilder, %.2f Mbit/s\n", br, spec[0], len(frames), float64(total*8)/10/1e6)
	}
	os.Exit(m.Run())
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestLatencyMatrix(t *testing.T) {
	im, err := StartImpairer(os.Getenv("POC_I_WAN_NS"))
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()

	dur, _ := time.ParseDuration(env("POC_I_DURATION", "20s"))
	transports := []Transport{UDP, TCP, TLS443}
	if v := os.Getenv("POC_I_TRANSPORTS"); v != "" {
		transports = nil
		for _, s := range strings.Split(v, ",") {
			transports = append(transports, Transport(s))
		}
	}
	brs := bitrateOrder
	if v := os.Getenv("POC_I_BITRATES"); v != "" {
		brs = strings.Split(v, ",")
	}
	var results []*Result
	for _, p := range profiles {
		if f := os.Getenv("POC_I_PROFILES"); f != "" && !strings.Contains(","+f+",", ","+p.Name+",") {
			continue
		}
		for _, br := range brs {
			for _, tr := range transports {
				im.Set(Profile{}) // Verbindungsaufbau ohne Störung (nicht Teil der Messung)
				im.Dropped.Store(0)
				ctx, cancel := context.WithTimeout(context.Background(), dur+2*time.Minute)
				done := make(chan struct{})
				go func() {
					time.Sleep(4 * time.Second)
					im.Set(p)
					close(done)
				}()
				res, err := Measure(ctx, Params{Transport: tr, Profile: p.Name, Bitrate: br, Frames: bitrates[br],
					FPS: 30, Warmup: 6 * time.Second, Duration: dur})
				cancel()
				<-done
				if err != nil {
					t.Errorf("%s/%s/%s: %v", p.Name, br, tr, err)
					continue
				}
				want := map[Transport]string{UDP: "relay/udp", TCP: "relay/tcp", TLS443: "relay/tls"}[tr]
				if res.RelayProtocol != want {
					t.Errorf("%s/%s: Relay-Protokoll %q, erwartet %q", p.Name, tr, res.RelayProtocol, want)
				}
				b, _ := json.Marshal(res)
				fmt.Printf("RESULT %s dropped=%d\n", b, im.Dropped.Load())
				results = append(results, res)
			}
		}
	}
	im.Set(Profile{})
	fmt.Println()
	fmt.Println("| Profil | Bitrate | Transport | Bild p50 | Bild p95 | Bilder > 200 ms oder fehlend | Eingabe zuverlässig RTT p50 / p95 | Maus (unzuverlässig) RTT p50 / Verlust |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, r := range results {
		fmt.Printf("| %s | %s | %s | %s | %s | %.1f %% | %s / %s | %s / %.1f %% |\n",
			r.Profile, r.Bitrate, r.Transport, fms(r.FrameP50ms), fms(r.FrameP95ms), r.FramesBadPct,
			fms(r.InputReliableP50), fms(r.InputReliableP95), fms(r.InputFastP50), r.InputFastLossPct)
	}
}

func fms(v float64) string {
	switch {
	case v < 0:
		return "–"
	case v >= 1000:
		return fmt.Sprintf("%.1f s", v/1000)
	default:
		return fmt.Sprintf("%.0f ms", v)
	}
}

// TestSNIRouterRejectsUnknownName: Eine TLS-Verbindung mit fremdem Servernamen wird
// nicht weitergeleitet (kein offener TCP-Tunnel über Port 443).
func TestSNIRouterRejectsUnknownName(t *testing.T) {
	r, err := StartSNIRouter("127.0.0.1:0", map[string]string{TURNHost: "127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	c, err := net.Dial("tcp4", r.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// Minimaler ClientHello über crypto/tls mit fremdem Namen
	tc := tlsClient(c, "intern.example")
	_ = tc.SetDeadline(time.Now().Add(3 * time.Second))
	if err := tc.Handshake(); err == nil {
		t.Fatal("Handshake mit unbekanntem Namen gelungen")
	}
}

// TestTCPGoodputUnderProfiles prüft die Störungs-Simulation selbst: Wie viel schafft
// eine einzelne TCP-Verbindung über eine gestörte Teilstrecke (Client → Relay)? Vergleichswert ist die
// Mathis-Formel (MSS/RTT · 1,22/√p), die für Reno-artige Staukontrolle gilt.
func TestTCPGoodputUnderProfiles(t *testing.T) {
	im, err := StartImpairer(os.Getenv("POC_I_WAN_NS"))
	if err != nil {
		t.Fatal(err)
	}
	defer im.Close()
	fmt.Println("| Profil | Verbindungsaufbau (≈ 1 RTT), Median aus 20 | TCP-Durchsatz | verworfen / weitergeleitet |")
	fmt.Println("| --- | --- | --- | --- |")
	for _, p := range profiles {
		im.Set(p)
		var rtts []time.Duration
		for range 20 {
			t0 := time.Now()
			c, err := net.DialTimeout("tcp4", ServerIP+":9000", 5*time.Second)
			if err == nil {
				rtts = append(rtts, time.Since(t0))
				c.Close()
			}
		}
		rtt, _, _, _ := pct(rtts)
		im.Dropped.Store(0)
		im.Passed.Store(0)
		c, err := net.Dial("tcp4", ServerIP+":9000") // Senke im Namespace „Server“
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64*1024)
		var n int64
		deadline := time.Now().Add(8 * time.Second)
		start := time.Now()
		_ = c.SetWriteDeadline(deadline)
		for time.Now().Before(deadline) {
			k, err := c.Write(buf)
			n += int64(k)
			if err != nil {
				break
			}
		}
		c.Close()
		d, ps := im.Dropped.Load(), im.Passed.Load()
		fmt.Printf("| %s | %.0f ms | %.1f Mbit/s | %d / %d (%.2f %%) |\n", p.Name, rtt, float64(n*8)/time.Since(start).Seconds()/1e6,
			d, ps, 100*float64(d)/float64(max(1, d+ps)))
	}
	im.Set(Profile{})
}
