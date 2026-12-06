// Package tenantctx erzeugt den signierten, verbindungsgebundenen
// Tenant-Kontext nach ADR-0022 und führt Datenbankarbeit in einer Transaktion
// mit diesem Kontext aus.
//
// Die Mandantenliste muss aus der serverseitig verifizierten Identität
// stammen, nie aus Eingaben von Browser, Agent oder Webhook (CLAUDE.md
// Abschnitt 3).
package tenantctx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DefaultTTL ist die Gültigkeit eines Kontexts (ADR-0022).
	DefaultTTL = 60 * time.Second
	// MinKeyLen ist die Mindestlänge des HMAC-Schlüssels in Byte.
	MinKeyLen = 32
	// MaxTenants begrenzt die Mandantenliste je Kontext. Die Datenbank lehnt
	// größere Kontexte ab (Obergrenze in ctx.allowed_tenants()).
	MaxTenants = 3000
	// Setting ist der Name der transaktionslokalen PostgreSQL-Variable.
	Setting = "daemonica.ctx"
)

var (
	keyIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	uuidRe  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Key ist ein HMAC-Schlüssel. Derselbe Schlüssel liegt in ctx.hmac_keys und
// ist dort nur für die Rolle daemonica_ctx lesbar.
type Key struct {
	ID     string
	Secret []byte
}

// Validate prüft Schlüssel-ID und Länge.
func (k Key) Validate() error {
	if !keyIDRe.MatchString(k.ID) {
		return fmt.Errorf("tenantctx: ungültige Schlüssel-ID %q", k.ID)
	}
	if len(k.Secret) < MinKeyLen {
		return fmt.Errorf("tenantctx: Schlüssel muss mindestens %d Byte lang sein", MinKeyLen)
	}
	return nil
}

// Signer signiert Kontexte mit dem aktuellen Schlüssel.
type Signer struct {
	key Key
	ttl time.Duration
	now func() time.Time
}

// Option verändert einen Signer.
type Option func(*Signer)

// WithTTL setzt die Gültigkeit (5 s bis 5 min).
func WithTTL(d time.Duration) Option { return func(s *Signer) { s.ttl = d } }

// WithClock ersetzt die Uhr (nur für Tests).
func WithClock(now func() time.Time) Option { return func(s *Signer) { s.now = now } }

// NewSigner erzeugt einen Signer für den aktuellen Schlüssel.
func NewSigner(k Key, opts ...Option) (*Signer, error) {
	if err := k.Validate(); err != nil {
		return nil, err
	}
	s := &Signer{key: Key{ID: k.ID, Secret: append([]byte(nil), k.Secret...)}, ttl: DefaultTTL, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	if s.ttl < 5*time.Second || s.ttl > 5*time.Minute {
		return nil, fmt.Errorf("tenantctx: TTL %s außerhalb von 5s bis 5m", s.ttl)
	}
	return s, nil
}

// KeyID liefert die ID des Signierschlüssels.
func (s *Signer) KeyID() string { return s.key.ID }

type payload struct {
	Tenants []string `json:"tenants"`
	PID     uint32   `json:"pid"`
	Exp     int64    `json:"exp"`
}

// NormalizeTenants prüft Mandanten-IDs (UUID), wandelt sie in Kleinbuchstaben
// und entfernt Duplikate.
func NormalizeTenants(tenants []string) ([]string, error) {
	if len(tenants) > MaxTenants {
		return nil, fmt.Errorf("tenantctx: %d Mandanten, höchstens %d erlaubt", len(tenants), MaxTenants)
	}
	out := make([]string, 0, len(tenants))
	seen := make(map[string]struct{}, len(tenants))
	for _, t := range tenants {
		t = strings.ToLower(t)
		if !uuidRe.MatchString(t) {
			return nil, fmt.Errorf("tenantctx: ungültige Mandanten-ID %q", t)
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out, nil
}

// Token baut den Wert für daemonica.ctx, gebunden an die Backend-PID der
// Datenbankverbindung.
func (s *Signer) Token(pid uint32, tenants []string) (string, error) {
	if pid == 0 {
		return "", errors.New("tenantctx: PID fehlt")
	}
	norm, err := NormalizeTenants(tenants)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(payload{Tenants: norm, PID: pid, Exp: s.now().Add(s.ttl).Unix()})
	if err != nil {
		return "", err
	}
	signed := "v1." + s.key.ID + "." + hex.EncodeToString(body)
	m := hmac.New(sha256.New, s.key.Secret)
	m.Write([]byte(signed))
	return signed + "." + hex.EncodeToString(m.Sum(nil)), nil
}

// Set setzt den signierten Kontext transaktionslokal in tx.
func (s *Signer) Set(ctx context.Context, tx pgx.Tx, tenants []string) error {
	tok, err := s.Token(tx.Conn().PgConn().PID(), tenants)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "SELECT set_config($1, $2, true)", Setting, tok)
	return err
}

// InTx öffnet eine Transaktion, setzt den Kontext für tenants und ruft fn auf.
// Nach Commit oder Rollback ist der Kontext automatisch wieder leer, auch wenn
// die Verbindung in den Pool zurückgeht. Das ist der einzige vorgesehene Weg
// für mandantengebundene Datenbankzugriffe (ADR-0022).
func (s *Signer) InTx(ctx context.Context, pool *pgxpool.Pool, tenants []string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := s.Set(ctx, tx, tenants); err != nil {
			return err
		}
		return fn(tx)
	})
}
