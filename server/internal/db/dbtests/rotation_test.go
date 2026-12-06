package dbtests

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbadmin"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

// Auflage ADR-0022 „Schlüsselrotation“: neuer Schlüssel anlegen, Backend
// umstellen, alten Schlüssel nach Ablauf der Kontext-TTL löschen.
func TestKeyRotation(t *testing.T) {
	e := dbtest.New(t)
	seedTenants(t, e)

	sees := func(s *tenantctx.Signer) error {
		return s.InTx(bg, e.App, []string{tenantA}, func(tx pgx.Tx) error {
			_, err := count(tx, "SELECT count(*) FROM core.tenants")
			return err
		})
	}
	old := e.Signer
	k2, err := tenantctx.GenerateKey("k2")
	if err != nil {
		t.Fatal(err)
	}
	e.AddKey(t, k2)
	next, err := tenantctx.NewSigner(k2)
	if err != nil {
		t.Fatal(err)
	}

	// Übergangsphase: beide Schlüssel gültig.
	if err := sees(old); err != nil {
		t.Fatalf("alter Schlüssel in der Übergangsphase: %v", err)
	}
	if err := sees(next); err != nil {
		t.Fatalf("neuer Schlüssel: %v", err)
	}

	c, err := e.Migrator.Acquire(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	ids, err := dbadmin.KeyIDs(bg, c.Conn())
	if err != nil || len(ids) != 2 {
		t.Fatalf("erwartet 2 Schlüssel, bekam %v (%v)", ids, err)
	}
	if err := dbadmin.RetireKey(bg, c.Conn(), "k1"); err != nil {
		t.Fatal(err)
	}

	// Nach dem Löschen: alter Schlüssel abgewiesen, neuer gültig.
	if err := sees(old); !isDenied(err) {
		t.Fatalf("alter Schlüssel muss nach dem Löschen abgewiesen werden, bekam %v", err)
	}
	if err := sees(next); err != nil {
		t.Fatalf("neuer Schlüssel nach Rotation: %v", err)
	}

	// Der letzte Schlüssel kann nicht gelöscht werden; unbekannte IDs scheitern.
	if err := dbadmin.RetireKey(bg, c.Conn(), "k2"); err == nil {
		t.Fatal("letzter Schlüssel wurde gelöscht")
	}
	if err := dbadmin.RetireKey(bg, c.Conn(), "gibt-es-nicht"); err == nil {
		t.Fatal("unbekannter Schlüssel ohne Fehler")
	}
	if err := dbadmin.AddKey(bg, c.Conn(), k2); err == nil {
		t.Fatal("doppelte Schlüssel-ID wurde angelegt")
	}
	if err := sees(next); err != nil {
		t.Fatalf("nach fehlgeschlagenen Versuchen muss k2 weiter gelten: %v", err)
	}
}
