package latency

import (
	"context"
	"math/rand/v2"
	"os"
	"sync"
	"sync/atomic"
	"time"

	nfqueue "github.com/florianl/go-nfqueue/v2"
)

// Profile beschreibt eine schlechte Leitung je Teilstrecke (Gerät ↔ Relay bzw.
// Techniker ↔ Relay) und je Richtung.
type Profile struct {
	Name   string
	Delay  time.Duration // Grundverzögerung
	Jitter time.Duration // gleichverteilt ±Jitter
	Loss   float64       // Anteil verworfener Pakete (0.01 = 1 %)
}

// Impairer verzögert und verwirft Pakete im Kernel über NFQUEUE. Der Kernel des
// Testcontainers hat kein netem; NFQUEUE wirkt aber genauso auf Paketebene, also
// sehen auch TCP-Verbindungen echte Verluste und reagieren mit Neusendungen.
// Die Reihenfolge bleibt je Richtung erhalten (keine Umordnung durch Jitter).
//
// Die Pakete werden in einem eigenen „WAN“-Namespace beim Weiterleiten gestört
// (FORWARD-Kette, Regeln setzt run.sh): Queue 1 = Clients → Relay, Queue 2 = Relay →
// Clients. Würde man sie auf dem sendenden Rechner selbst zurückhalten, bremst Linux
// die TCP-Verbindung künstlich aus (TCP Small Queues zählt zurückgehaltene Pakete
// als noch nicht gesendet); das hat ein erster Versuch gezeigt.
type Impairer struct {
	mu      sync.Mutex
	profile Profile
	queues  []*nfqueue.Nfqueue
	cancel  context.CancelFunc
	Dropped atomic.Int64
	Passed  atomic.Int64
}

func StartImpairer(netnsPath string) (*Impairer, error) {
	ns, err := os.Open(netnsPath)
	if err != nil {
		return nil, err
	}
	defer ns.Close()
	ctx, cancel := context.WithCancel(context.Background())
	im := &Impairer{cancel: cancel}
	for _, q := range []uint16{1, 2} {
		nf, err := nfqueue.Open(&nfqueue.Config{
			NetNS:        int(ns.Fd()),
			NfQueue:      q,
			MaxPacketLen: 64,
			MaxQueueLen:  20000,
			Copymode:     nfqueue.NfQnlCopyMeta,
			WriteTimeout: 50 * time.Millisecond,
		})
		if err != nil {
			im.Close()
			return nil, err
		}
		im.queues = append(im.queues, nf)
		type held struct {
			id  uint32
			due time.Time
		}
		ch := make(chan held, 20000)
		var last time.Time // nur im Callback benutzt (ein Leser je Queue)
		hook := func(a nfqueue.Attribute) int {
			if a.PacketID == nil {
				return 0
			}
			id := *a.PacketID
			im.mu.Lock()
			p := im.profile
			im.mu.Unlock()
			if p.Loss > 0 && rand.Float64() < p.Loss {
				im.Dropped.Add(1)
				_ = nf.SetVerdict(id, nfqueue.NfDrop)
				return 0
			}
			d := p.Delay
			if p.Jitter > 0 {
				d += time.Duration((rand.Float64()*2 - 1) * float64(p.Jitter))
			}
			due := time.Now().Add(max(d, 0))
			if due.Before(last) {
				due = last
			}
			last = due
			ch <- held{id, due}
			return 0
		}
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case h := <-ch:
					if w := time.Until(h.due); w > 0 {
						time.Sleep(w)
					}
					im.Passed.Add(1)
					_ = nf.SetVerdict(h.id, nfqueue.NfAccept)
				}
			}
		}()
		if err := nf.RegisterWithErrorFunc(ctx, hook, func(e error) int { return 0 }); err != nil {
			im.Close()
			return nil, err
		}
	}
	return im, nil
}

func (im *Impairer) Set(p Profile) {
	im.mu.Lock()
	im.profile = p
	im.mu.Unlock()
}

func (im *Impairer) Close() {
	im.cancel()
	for _, q := range im.queues {
		_ = q.Close()
	}
}
