package latency

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// ServerIP ist die Adresse des Relays im Namespace „Server“ (siehe run.sh).
const ServerIP = "10.0.2.2"

// Transport bestimmt, wie Gerät und Techniker den Relay erreichen.
type Transport string

const (
	UDP    Transport = "udp"    // turn: über UDP 3478 (Standard-TURN)
	TCP    Transport = "tcp"    // turn: über TCP 3478, ohne TLS (zum Vergleich)
	TLS443 Transport = "tls443" // turns: über Port 443 durch die SNI-Weiterleitung (E-09)
)

func (t Transport) url() string {
	switch t {
	case UDP:
		return "turn:" + ServerIP + ":3478?transport=udp"
	case TCP:
		return "turn:" + ServerIP + ":3478?transport=tcp"
	default:
		return "turns:" + TURNHost + ":443?transport=tcp"
	}
}

// Params einer Messung.
type Params struct {
	Transport Transport
	Profile   string
	Bitrate   string   // nur Beschriftung
	Frames    [][]byte // VP8-Bilder, in Schleife gesendet
	FPS       int
	Warmup    time.Duration
	Duration  time.Duration
}

// Result einer Messung.
type Result struct {
	Transport     Transport `json:"transport"`
	Profile       string    `json:"profile"`
	Bitrate       string    `json:"bitrate"`
	RelayProtocol string    `json:"relay_protocol"`
	// Bilder: aufgenommen = was der Bildschirm im Messfenster erzeugt hat. Kann der
	// Sender nicht schnell genug schreiben (TCP-Stau), verwirft er Bilder wie ein Encoder.
	FramesCaptured int     `json:"frames_captured"`
	FramesSkipped  int     `json:"frames_skipped_at_sender"`
	FramesOK       int     `json:"frames_ok"`
	FrameMissPct   float64 `json:"frame_missing_pct"`
	FrameP50ms     float64 `json:"frame_p50_ms"`
	FrameP95ms     float64 `json:"frame_p95_ms"`
	FrameP99ms     float64 `json:"frame_p99_ms"`
	FrameMaxms     float64 `json:"frame_max_ms"`
	FramesBadPct   float64 `json:"frames_late_or_missing_pct"` // > 200 ms oder fehlend
	// Eingaben über zwei Datenkanäle: zuverlässig+geordnet (Tasten) und
	// unzuverlässig+ungeordnet (Mausbewegung). RTT Techniker → Gerät → Techniker.
	InputReliableP50  float64 `json:"input_reliable_rtt_p50_ms"`
	InputReliableP95  float64 `json:"input_reliable_rtt_p95_ms"`
	InputReliableP99  float64 `json:"input_reliable_rtt_p99_ms"`
	InputFastP50      float64 `json:"input_fast_rtt_p50_ms"`
	InputFastP95      float64 `json:"input_fast_rtt_p95_ms"`
	InputFastLossPct  float64 `json:"input_fast_loss_pct"`
	ConnectMs         float64 `json:"connect_ms"`
	inputReliableSent int
}

func api() (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		return nil, err
	}
	ir := &interceptor.Registry{}
	// NACK (Neusendung verlorener Pakete) und RTCP-Berichte wie im Browser.
	if err := webrtc.RegisterDefaultInterceptors(m, ir); err != nil {
		return nil, err
	}
	var se webrtc.SettingEngine
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(ir), webrtc.WithSettingEngine(se)), nil
}

func config(t Transport) webrtc.Configuration {
	return webrtc.Configuration{
		ICEServers:         []webrtc.ICEServer{{URLs: []string{t.url()}, Username: User, Credential: Pass}},
		ICETransportPolicy: webrtc.ICETransportPolicyRelay,
	}
}

type frameRec struct {
	captured    time.Time
	sent        bool
	first, last uint16
}

type echoStats struct {
	mu   sync.Mutex
	rtts []time.Duration
	sent int
}

func (e *echoStats) onEcho(data []byte, from time.Time) {
	if len(data) != 8 {
		return
	}
	sent := time.Unix(0, int64(binary.BigEndian.Uint64(data)))
	if sent.Before(from) {
		return
	}
	e.mu.Lock()
	e.rtts = append(e.rtts, time.Since(sent))
	e.mu.Unlock()
}

// Measure baut eine Sitzung auf (Gerät sendet Video, Techniker sendet Eingaben) und misst.
func Measure(ctx context.Context, p Params) (*Result, error) {
	a, err := api()
	if err != nil {
		return nil, err
	}
	agent, err := a.NewPeerConnection(config(p.Transport))
	if err != nil {
		return nil, err
	}
	defer agent.Close()
	viewer, err := a.NewPeerConnection(config(p.Transport))
	if err != nil {
		return nil, err
	}
	defer viewer.Close()

	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "screen", "daemonica")
	if err != nil {
		return nil, err
	}
	sender, err := agent.AddTrack(track)
	if err != nil {
		return nil, err
	}
	go func() { // RTCP lesen, sonst verarbeitet der NACK-Responder keine Anfragen
		buf := make([]byte, 1500)
		for {
			if _, _, err := sender.Read(buf); err != nil {
				return
			}
		}
	}()
	ordered, unordered := true, false
	zero := uint16(0)
	for _, spec := range []struct {
		label string
		init  *webrtc.DataChannelInit
	}{
		{"input", &webrtc.DataChannelInit{Ordered: &ordered}},
		{"pointer", &webrtc.DataChannelInit{Ordered: &unordered, MaxRetransmits: &zero}},
	} {
		dc, err := agent.CreateDataChannel(spec.label, spec.init)
		if err != nil {
			return nil, err
		}
		dc.OnMessage(func(m webrtc.DataChannelMessage) { _ = dc.Send(m.Data) }) // Echo
	}

	measFrom := time.Now().Add(365 * 24 * time.Hour) // wird nach Verbindungsaufbau gesetzt
	var fromMu sync.RWMutex
	from := func() time.Time { fromMu.RLock(); defer fromMu.RUnlock(); return measFrom }

	// Empfang: erste Ankunftszeit je Sequenznummer
	var mu sync.Mutex
	arrival := map[uint16]time.Time{}
	viewer.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			pk, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			now := time.Now()
			mu.Lock()
			if _, ok := arrival[pk.SequenceNumber]; !ok {
				arrival[pk.SequenceNumber] = now
			}
			mu.Unlock()
		}
	})
	var reliable, fast echoStats
	open := make(chan *webrtc.DataChannel, 2)
	viewer.OnDataChannel(func(d *webrtc.DataChannel) {
		st := &reliable
		if d.Label() == "pointer" {
			st = &fast
		}
		d.OnMessage(func(m webrtc.DataChannelMessage) { st.onEcho(m.Data, from()) })
		d.OnOpen(func() { open <- d })
	})

	connected := make(chan struct{})
	var once sync.Once
	viewer.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) {
		if s == webrtc.ICEConnectionStateConnected {
			once.Do(func() { close(connected) })
		}
	})
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := signal(cctx, agent, viewer); err != nil {
		return nil, err
	}
	select {
	case <-connected:
	case <-cctx.Done():
		return nil, fmt.Errorf("keine Verbindung über %s: %w", p.Transport, cctx.Err())
	}
	chans := map[string]*webrtc.DataChannel{}
	for len(chans) < 2 {
		select {
		case d := <-open:
			chans[d.Label()] = d
		case <-cctx.Done():
			return nil, errors.New("Datenkanäle nicht offen")
		}
	}
	res := &Result{Transport: p.Transport, Profile: p.Profile, Bitrate: p.Bitrate,
		ConnectMs: ms(time.Since(start)), RelayProtocol: relayProtocol(viewer)}

	fromMu.Lock()
	measFrom = time.Now().Add(p.Warmup)
	fromMu.Unlock()
	measTo := from().Add(p.Duration)
	sctx, stop := context.WithDeadline(ctx, measTo)
	defer stop()

	// Bildschirm: erzeugt fps Bilder; Schreiber schickt sie. Ist der Schreiber noch
	// beschäftigt (Stau), wird das neue Bild verworfen – wie bei einem echten Encoder.
	type capFrame struct {
		idx int
		at  time.Time
	}
	var recs []frameRec
	var recMu sync.Mutex
	queue := make(chan capFrame, 1)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { // Bildschirm
		defer wg.Done()
		defer close(queue)
		t := time.NewTicker(time.Second / time.Duration(p.FPS))
		defer t.Stop()
		for i := 0; ; i++ {
			select {
			case <-sctx.Done():
				return
			case now := <-t.C:
				inWin := now.After(from())
				recMu.Lock()
				ri := -1
				if inWin {
					recs = append(recs, frameRec{captured: now})
					ri = len(recs) - 1
				}
				recMu.Unlock()
				select {
				case queue <- capFrame{idx: ri, at: now}:
				default: // Schreiber hängt: Bild verwerfen
				}
				_ = i
			}
		}
	}()
	go func() { // Schreiber (Encoder-Ausgang → Netz)
		defer wg.Done()
		pk := rtp.NewPacketizer(1200, 96, 0x1234abcd, &codecs.VP8Payloader{EnablePictureID: true}, rtp.NewFixedSequencer(1), 90000)
		n := 0
		for f := range queue {
			pkts := pk.Packetize(p.Frames[n%len(p.Frames)], uint32(90000/p.FPS))
			n++
			for _, pk := range pkts {
				if err := track.WriteRTP(pk); err != nil {
					return
				}
			}
			if f.idx >= 0 && len(pkts) > 0 {
				recMu.Lock()
				recs[f.idx].sent = true
				recs[f.idx].first = pkts[0].SequenceNumber
				recs[f.idx].last = pkts[len(pkts)-1].SequenceNumber
				recMu.Unlock()
			}
		}
	}()
	go func() { // Eingaben alle 20 ms auf beiden Kanälen
		defer wg.Done()
		t := time.NewTicker(20 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case now := <-t.C:
				var b [8]byte
				binary.BigEndian.PutUint64(b[:], uint64(now.UnixNano()))
				if now.After(from()) {
					reliable.mu.Lock()
					reliable.sent++
					reliable.mu.Unlock()
					fast.mu.Lock()
					fast.sent++
					fast.mu.Unlock()
				}
				_ = chans["input"].Send(b[:])
				_ = chans["pointer"].Send(b[:])
			}
		}
	}()
	wg.Wait()
	// Nachlauf: späte Pakete und Echos dürfen noch ankommen (bis 3 s).
	time.Sleep(3 * time.Second)

	mu.Lock()
	defer mu.Unlock()
	recMu.Lock()
	defer recMu.Unlock()
	var lat []time.Duration
	bad := 0
	for _, f := range recs {
		if !f.sent {
			res.FramesSkipped++
			bad++
			continue
		}
		var lastArr time.Time
		ok := true
		for s := f.first; ; s++ {
			at, got := arrival[s]
			if !got {
				ok = false
				break
			}
			if at.After(lastArr) {
				lastArr = at
			}
			if s == f.last {
				break
			}
		}
		if !ok {
			bad++
			continue
		}
		d := lastArr.Sub(f.captured)
		lat = append(lat, d)
		if d > 200*time.Millisecond {
			bad++
		}
	}
	res.FramesCaptured = len(recs)
	res.FramesOK = len(lat)
	if len(recs) > 0 {
		res.FrameMissPct = 100 * float64(len(recs)-len(lat)) / float64(len(recs))
		res.FramesBadPct = 100 * float64(bad) / float64(len(recs))
	}
	res.FrameP50ms, res.FrameP95ms, res.FrameP99ms, res.FrameMaxms = pct(lat)
	reliable.mu.Lock()
	res.InputReliableP50, res.InputReliableP95, res.InputReliableP99, _ = pct(reliable.rtts)
	res.inputReliableSent = reliable.sent
	reliable.mu.Unlock()
	fast.mu.Lock()
	res.InputFastP50, res.InputFastP95, _, _ = pct(fast.rtts)
	if fast.sent > 0 {
		res.InputFastLossPct = 100 * float64(max(0, fast.sent-len(fast.rtts))) / float64(fast.sent)
	}
	fast.mu.Unlock()
	return res, nil
}

func signal(ctx context.Context, offerer, answerer *webrtc.PeerConnection) error {
	o, err := offerer.CreateOffer(nil)
	if err != nil {
		return err
	}
	g1 := webrtc.GatheringCompletePromise(offerer)
	if err := offerer.SetLocalDescription(o); err != nil {
		return err
	}
	select {
	case <-g1:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := answerer.SetRemoteDescription(*offerer.LocalDescription()); err != nil {
		return err
	}
	ans, err := answerer.CreateAnswer(nil)
	if err != nil {
		return err
	}
	g2 := webrtc.GatheringCompletePromise(answerer)
	if err := answerer.SetLocalDescription(ans); err != nil {
		return err
	}
	select {
	case <-g2:
	case <-ctx.Done():
		return ctx.Err()
	}
	return offerer.SetRemoteDescription(*answerer.LocalDescription())
}

// relayProtocol liefert Kandidatentyp und Protokoll zwischen Techniker und Relay im gewählten Paar.
func relayProtocol(pc *webrtc.PeerConnection) string {
	stats := pc.GetStats()
	for _, s := range stats {
		if p, ok := s.(webrtc.ICECandidatePairStats); ok && p.Nominated && p.State == webrtc.StatsICECandidatePairStateSucceeded {
			if c, ok := stats[p.LocalCandidateID].(webrtc.ICECandidateStats); ok {
				return fmt.Sprintf("%s/%s", c.CandidateType, c.RelayProtocol)
			}
		}
	}
	return "unbekannt"
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func pct(v []time.Duration) (p50, p95, p99, mx float64) {
	if len(v) == 0 {
		return -1, -1, -1, -1
	}
	s := append([]time.Duration(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	at := func(q float64) float64 { return ms(s[min(len(s)-1, int(q*float64(len(s))))]) }
	return at(0.50), at(0.95), at(0.99), ms(s[len(s)-1])
}
