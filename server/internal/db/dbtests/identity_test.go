package dbtests

import (
	"testing"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
)

// TestIdentityGrants prüft die Rechte der Laufzeitrollen auf die globalen
// Identity-Tabellen (Migration 00006): kein Löschen, keine Änderung von
// Anmeldename, Kontoart oder Token-Hashes, keine fremden sys-Funktionen.
func TestIdentityGrants(t *testing.T) {
	e := dbtest.New(t)
	if _, err := e.Super.Exec(bg, `INSERT INTO iam.users (id, login, display_name, kind, msp_role)
	        VALUES ('11111111-0000-4000-8000-000000000001', 'admin', 'A', 'msp', 'platform_admin')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Super.Exec(bg, `INSERT INTO iam.sessions (user_id, token_digest, idle_expires_at, expires_at)
	        VALUES ('11111111-0000-4000-8000-000000000001', sha256('x'), now() + interval '1 hour', now() + interval '2 hours')`); err != nil {
		t.Fatal(err)
	}
	denied := []string{
		"DELETE FROM iam.users",
		"DELETE FROM iam.sessions",
		"DELETE FROM iam.one_time_tokens",
		"UPDATE iam.users SET login = 'root'",
		"UPDATE iam.users SET kind = 'customer'",
		"UPDATE iam.users SET id = gen_random_uuid()",
		"UPDATE iam.sessions SET user_id = user_id",
		"UPDATE iam.sessions SET expires_at = now() + interval '10 years'",
		"UPDATE iam.one_time_tokens SET expires_at = now() + interval '10 years'",
		"TRUNCATE iam.sessions",
		"SELECT sys.purge_identity(interval '1 day')",
		"SELECT * FROM sys.claim_jobs(ARRAY['x'], 1, interval '1 minute')",
		"SELECT sys.reap_expired_job_leases()",
		"CREATE TABLE iam.evil (x int)",
		// MFA (00007): Benutzer-Bezug und Zeitpunkte nicht änderbar.
		"UPDATE iam.mfa_totp SET user_id = user_id",
		"UPDATE iam.recovery_codes SET code_digest = sha256('z')",
		"UPDATE iam.recovery_codes SET user_id = user_id",
		"TRUNCATE iam.mfa_totp",
	}
	for _, q := range denied {
		if _, err := e.App.Exec(bg, q); !isPermissionDenied(err) {
			t.Errorf("daemonica_app: %q nicht abgewiesen: %v", q, err)
		}
	}
	// Worker hat auf iam gar keinen direkten Zugriff, nur sys.purge_identity.
	for _, q := range []string{"SELECT * FROM iam.users", "SELECT * FROM iam.sessions", "SELECT * FROM iam.mfa_totp", "SELECT * FROM iam.recovery_codes"} {
		if _, err := e.Worker.Exec(bg, q); !isPermissionDenied(err) {
			t.Errorf("daemonica_worker: %q nicht abgewiesen: %v", q, err)
		}
	}
	if _, err := e.Worker.Exec(bg, "SELECT sys.purge_identity(interval '1 day')"); err != nil {
		t.Errorf("worker purge: %v", err)
	}
	if _, err := e.Worker.Exec(bg, "SELECT sys.purge_identity(interval '1 hour')"); err == nil {
		t.Error("purge with keep < 1 day accepted")
	}
	// Prüf-Constraints: MSP-Konten immer mit MFA-Pflicht und Rolle.
	for _, q := range []string{
		"UPDATE iam.users SET mfa_required = false",
		"UPDATE iam.users SET msp_role = NULL",
		"INSERT INTO iam.users (login, display_name, kind) VALUES ('Gross', 'G', 'customer')",
		"INSERT INTO iam.users (login, display_name, kind, msp_role) VALUES ('c1', 'C', 'customer', 'msp_admin')",
		// TOTP-Geheimnis nur verschlüsselt, Codes nur als 32-Byte-Hash.
		"INSERT INTO iam.mfa_totp (user_id, secret_sealed) VALUES ('11111111-0000-4000-8000-000000000001', 'klartext')",
		"INSERT INTO iam.recovery_codes (user_id, code_digest) VALUES ('11111111-0000-4000-8000-000000000001', 'ABCDE')",
	} {
		if _, err := e.App.Exec(bg, q); err == nil {
			t.Errorf("%q accepted", q)
		}
	}
}

// TestMSPTenantLookup: sys.msp_tenant_id liefert nur die ID des MSP, keine
// Kundenmandanten, und höchstens einen MSP je Installation (D-09).
func TestMSPTenantLookup(t *testing.T) {
	e := dbtest.New(t)
	var id string
	if err := e.App.QueryRow(bg, "SELECT coalesce(sys.msp_tenant_id()::text, '')").Scan(&id); err != nil || id != "" {
		t.Fatalf("vor Einrichtung: %q %v", id, err)
	}
	e.CreateTenants(t, tenantA)
	if _, err := e.Super.Exec(bg, "INSERT INTO core.tenants (id, name, kind) VALUES ($1, 'MSP', 'msp')", tenantB); err != nil {
		t.Fatal(err)
	}
	if err := e.App.QueryRow(bg, "SELECT sys.msp_tenant_id()::text").Scan(&id); err != nil || id != tenantB {
		t.Fatalf("msp id %q %v", id, err)
	}
	if _, err := e.Super.Exec(bg, "INSERT INTO core.tenants (id, name, kind) VALUES ($1, 'MSP2', 'msp')", tenantC); err == nil {
		t.Fatal("zweiter MSP-Mandant angelegt")
	}
	// Die Anwendung sieht ohne Kontext weiterhin keine Mandanten.
	var n int
	if err := e.App.QueryRow(bg, "SELECT count(*) FROM core.tenants").Scan(&n); err != nil || n != 0 {
		t.Fatalf("tenants sichtbar: %d %v", n, err)
	}
}
