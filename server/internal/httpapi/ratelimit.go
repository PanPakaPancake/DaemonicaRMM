package httpapi

import (
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// ipLimiter ist ein Token-Bucket je Client-IP im Speicher. Er ergänzt die
// kontobezogene Sperre (D-12), damit ein Angreifer nicht viele Konten von
// einer Adresse aus durchprobieren kann. Bei mehreren Serverprozessen gilt
// das Limit je Prozess (Phase 1: ein Prozess, ADR-0003).
type ipLimiter struct {
	mu      sync.Mutex
	rate    float64 // Tokens pro Sekunde
	burst   float64
	buckets map[netip.Addr]*bucket
	max     int
	now     func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newIPLimiter(perMinute, burst, maxEntries int) *ipLimiter {
	return &ipLimiter{
		rate: float64(perMinute) / 60, burst: float64(burst),
		buckets: map[netip.Addr]*bucket{}, max: maxEntries, now: time.Now,
	}
}

// allow verbraucht ein Token. Bei Ablehnung liefert es die Wartezeit.
func (l *ipLimiter) allow(ip netip.Addr) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= l.max {
			l.evict(now)
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[ip] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
}

// evict entfernt volle Buckets; reicht das nicht, wird die Tabelle geleert
// (Schutz vor Speicherverbrauch durch viele Adressen).
func (l *ipLimiter) evict(now time.Time) {
	for ip, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.buckets, ip)
		}
	}
	if len(l.buckets) >= l.max {
		clear(l.buckets)
	}
}

// rateLimit begrenzt die Anfragen je Client-IP.
func rateLimit(l *ipLimiter, trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ok, wait := l.allow(clientIP(r, trusted))
			if !ok {
				secs := int(wait/time.Second) + 1
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				writeProblem(w, r, http.StatusTooManyRequests, CodeRateLimited, "Zu viele Anfragen, bitte später erneut versuchen")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
