// Package rtc enthält die Agent-Seite der Fernsteuerung für den Spike: eine
// WebRTC-Verbindung nur über den Relay, ein VP8-Videotrack (Bildschirm) und ein
// Datenkanal für Eingaben. Die Bildquelle ist eine vorab kodierte IVF-Datei;
// Bildschirmaufnahme und Encoder auf Windows sind nicht Teil des Spikes.
//
// PoC-Code, kein Produktcode.
package rtc

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/ivfreader"
)

// Frames ist ein VP8-Strom im Speicher.
type Frames struct {
	Data     [][]byte
	Interval time.Duration
}

func LoadIVF(path string) (*Frames, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, h, err := ivfreader.NewWith(f)
	if err != nil {
		return nil, err
	}
	if h.TimebaseDenominator == 0 {
		return nil, errors.New("rtc: invalid ivf timebase")
	}
	fr := &Frames{Interval: time.Second * time.Duration(h.TimebaseNumerator) / time.Duration(h.TimebaseDenominator)}
	for {
		frame, _, err := r.ParseNextFrame()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		fr.Data = append(fr.Data, frame)
	}
	return fr, nil
}

// ICE liefert die ICE-Konfiguration: nur TURN, nur Relay-Kandidaten.
func ICE(turnAddr, user, pass string) webrtc.Configuration {
	return webrtc.Configuration{
		ICEServers:         []webrtc.ICEServer{{URLs: []string{"turn:" + turnAddr + "?transport=udp"}, Username: user, Credential: pass}},
		ICETransportPolicy: webrtc.ICETransportPolicyRelay,
	}
}

// API liefert eine WebRTC-API ohne mDNS (im Relay-only-Betrieb nutzlos, und es
// würde lokale Namen im Netz ankündigen).
func API() *webrtc.API {
	var se webrtc.SettingEngine
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	return webrtc.NewAPI(webrtc.WithSettingEngine(se))
}

// Agent ist die Geräteseite einer Sitzung.
type Agent struct {
	PC    *webrtc.PeerConnection
	track *webrtc.TrackLocalStaticSample
}

// NewAgent erzeugt die Verbindung samt Videotrack und Eingabekanal (Echo für
// RTT-Messung; im Produkt: Eingaben nur nach Berechtigung an den Benutzerprozess).
func NewAgent(cfg webrtc.Configuration) (*Agent, error) {
	pc, err := API().NewPeerConnection(cfg)
	if err != nil {
		return nil, err
	}
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8}, "screen", "daemonica")
	if err != nil {
		return nil, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		return nil, err
	}
	go func() { // RTCP (z. B. NACK, PLI) lesen, damit der Puffer nicht volläuft
		buf := make([]byte, 1500)
		for {
			if _, _, err := sender.Read(buf); err != nil {
				return
			}
		}
	}()
	ordered := true
	dc, err := pc.CreateDataChannel("input", &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		return nil, err
	}
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if len(m.Data) > 1024 {
			return
		}
		if m.IsString {
			_ = dc.SendText(string(m.Data))
		} else {
			_ = dc.Send(m.Data)
		}
	})
	return &Agent{PC: pc, track: track}, nil
}

// Offer erstellt das SDP-Angebot nach vollständiger Kandidatensammlung (ohne Trickle).
func Offer(ctx context.Context, pc *webrtc.PeerConnection) (string, error) {
	o, err := pc.CreateOffer(nil)
	if err != nil {
		return "", err
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(o); err != nil {
		return "", err
	}
	select {
	case <-done:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return pc.LocalDescription().SDP, nil
}

// Answer verarbeitet ein Angebot und liefert die Antwort (Gegenseite).
func Answer(ctx context.Context, pc *webrtc.PeerConnection, offer string) (string, error) {
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", err
	}
	a, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(a); err != nil {
		return "", err
	}
	select {
	case <-done:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return pc.LocalDescription().SDP, nil
}

// Stream sendet die Frames in Endlosschleife im Takt, bis ctx endet.
func (a *Agent) Stream(ctx context.Context, f *Frames) {
	t := time.NewTicker(f.Interval)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := a.track.WriteSample(media.Sample{Data: f.Data[i%len(f.Data)], Duration: f.Interval}); err != nil {
			return
		}
	}
}
