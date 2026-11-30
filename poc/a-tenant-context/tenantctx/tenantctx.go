// Package tenantctx erzeugt den signierten Tenant-Kontext (Variante 2) und
// führt Datenbankarbeit in einer Transaktion mit diesem Kontext aus.
//
// PoC-Code, kein Produktcode.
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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Signer hält den HMAC-Schlüssel des Backends. Derselbe Schlüssel liegt in
// ctx.hmac_keys und ist dort nur für die Rolle daemonica_ctx lesbar.
type Signer struct {
	KeyID string
	Key   []byte
	TTL   time.Duration
	Now   func() time.Time // für Tests überschreibbar
}

type payload struct {
	Tenants []string `json:"tenants"`
	PID     uint32   `json:"pid"`
	Exp     int64    `json:"exp"`
}

// Token baut den Wert für daemonica.ctx.
// tenants muss aus der serverseitig verifizierten Identität stammen, nie aus Client-Eingaben.
func (s Signer) Token(pid uint32, tenants []string) (string, error) {
	if len(s.Key) < 32 {
		return "", errors.New("tenantctx: key must be at least 32 bytes")
	}
	for _, t := range tenants {
		if !uuidRe.MatchString(t) {
			return "", fmt.Errorf("tenantctx: invalid tenant id %q", t)
		}
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	ttl := s.TTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	if tenants == nil {
		tenants = []string{}
	}
	body, err := json.Marshal(payload{Tenants: tenants, PID: pid, Exp: now().Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	signed := "v1." + s.KeyID + "." + hex.EncodeToString(body)
	m := hmac.New(sha256.New, s.Key)
	m.Write([]byte(signed))
	return signed + "." + hex.EncodeToString(m.Sum(nil)), nil
}

// InTx öffnet eine Transaktion, setzt den signierten Kontext transaktionslokal und
// ruft fn auf. Nach Commit oder Rollback ist der Kontext automatisch wieder leer,
// auch wenn die Verbindung in den Pool zurückgeht.
func (s Signer) InTx(ctx context.Context, pool *pgxpool.Pool, tenants []string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		tok, err := s.Token(tx.Conn().PgConn().PID(), tenants)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT set_config('daemonica.ctx', $1, true)", tok); err != nil {
			return err
		}
		return fn(tx)
	})
}

// NaiveInTx ist Variante 1 (Basislinie): Tenant-ID ungeschützt in einer Sessionvariable.
func NaiveInTx(ctx context.Context, pool *pgxpool.Pool, tenant string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('daemonica.tenant_id', $1, true)", tenant); err != nil {
			return err
		}
		return fn(tx)
	})
}
