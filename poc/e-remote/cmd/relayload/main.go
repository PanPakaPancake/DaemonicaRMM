// relayload startet N Fernsteuerungssitzungen (Agent und Viewer, beide pion)
// über einen TURN-Relay, nur Relay-Kandidaten. Der Agent sendet einen VP8-Strom,
// der Viewer zählt empfangene Bytes und verlorene RTP-Pakete.
// Ausgabe am Ende: eine JSON-Zeile. PoC-Code, kein Produktcode.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/PanPakaPancake/DaemonicaRMM/poc/e-remote/rtc"
)

type result struct {
	Sessions  int     `json:"sessions"`
	Connected int64   `json:"connected"`
	Bytes     int64   `json:"bytes"`
	Packets   int64   `json:"packets"`
	Lost      int64   `json:"lost"`
	Seconds   float64 `json:"seconds"`
	Errors    int64   `json:"errors"`
}

func main() {
	turnAddr := flag.String("turn", "", "TURN-Adresse")
	creds := flag.String("creds", "", "Datei: je Zeile 'user pass' (zwei Zeilen je Sitzung: Agent, Viewer)")
	ivf := flag.String("ivf", "", "VP8-IVF-Datei")
	dur := flag.Duration("duration", 10*time.Second, "Messdauer")
	flag.Parse()

	frames, err := rtc.LoadIVF(*ivf)
	if err != nil {
		fail(err)
	}
	f, err := os.Open(*creds)
	if err != nil {
		fail(err)
	}
	var pairs [][2]string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if u, p, ok := strings.Cut(sc.Text(), " "); ok {
			pairs = append(pairs, [2]string{u, p})
		}
	}
	f.Close()
	n := len(pairs) / 2

	var res result
	res.Sessions = n
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var measuring atomic.Bool
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := session(ctx, *turnAddr, pairs[2*i], pairs[2*i+1], frames, &res, &measuring); err != nil {
				atomic.AddInt64(&res.Errors, 1)
				fmt.Fprintln(os.Stderr, "session:", err)
			}
		}()
	}
	// Warten, bis alle verbunden sind (höchstens 30 s), dann messen.
	deadline := time.Now().Add(30 * time.Second)
	for atomic.LoadInt64(&res.Connected) < int64(n) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(2 * time.Second) // Einschwingen
	measuring.Store(true)
	start := time.Now()
	time.Sleep(*dur)
	measuring.Store(false)
	res.Seconds = time.Since(start).Seconds()
	time.Sleep(500 * time.Millisecond) // Leser schließen ihr Messfenster mit dem nächsten Paket ab
	cancel()
	_ = json.NewEncoder(os.Stdout).Encode(res)
	os.Exit(0)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "relayload:", err)
	os.Exit(2)
}

func session(ctx context.Context, turnAddr string, ac, vc [2]string, frames *rtc.Frames, res *result, measuring *atomic.Bool) error {
	agent, err := rtc.NewAgent(rtc.ICE(turnAddr, ac[0], ac[1]))
	if err != nil {
		return err
	}
	defer agent.PC.Close()
	viewer, err := rtc.API().NewPeerConnection(rtc.ICE(turnAddr, vc[0], vc[1]))
	if err != nil {
		return err
	}
	defer viewer.Close()
	viewer.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		// Verlust = erwartete - empfangene Pakete im Messfenster, über die
		// höchste (erweiterte) Sequenznummer; robust gegen Umordnung.
		var ext, firstExt, highest int64
		var last uint16
		var started, inWindow bool
		var received int64
		flush := func() {
			if inWindow {
				expected := highest - firstExt + 1
				atomic.AddInt64(&res.Packets, received)
				atomic.AddInt64(&res.Lost, max(0, expected-received))
			}
		}
		defer flush()
		for {
			p, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			if !started {
				ext, started = int64(p.SequenceNumber), true
			} else {
				ext += int64(int16(p.SequenceNumber - last))
			}
			last = p.SequenceNumber
			if measuring.Load() {
				if !inWindow {
					inWindow, firstExt, highest = true, ext, ext
				}
				highest = max(highest, ext)
				received++
				atomic.AddInt64(&res.Bytes, int64(len(p.Payload)))
			} else if inWindow {
				flush()
				inWindow = false
				return
			}
		}
	})
	connected := make(chan struct{})
	var once sync.Once
	viewer.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) {
		if s == webrtc.ICEConnectionStateConnected {
			once.Do(func() { close(connected) })
		}
	})
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	offer, err := rtc.Offer(cctx, agent.PC)
	if err != nil {
		return err
	}
	answer, err := rtc.Answer(cctx, viewer, offer)
	if err != nil {
		return err
	}
	if err := agent.PC.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		return err
	}
	select {
	case <-connected:
		atomic.AddInt64(&res.Connected, 1)
	case <-cctx.Done():
		return fmt.Errorf("not connected: %w", cctx.Err())
	}
	agent.Stream(ctx, frames)
	return nil
}
