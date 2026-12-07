package dbtests

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbadmin"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/schemacheck"
)

const latestVersion = 7

// upgradeFrom ist der Stand des letzten gemergten Teils (M5 Teil 1), von dem aus ein
// Upgrade funktionieren muss.
const upgradeFrom = 6

func TestMigrationsFromEmptyAndUpgrade(t *testing.T) {
	// Upgrade-Pfad: Stand des letzten Meilensteins, dann alle restlichen Migrationen.
	e := dbtest.NewAt(t, upgradeFrom)
	v, err := dbadmin.CurrentVersion(bg, e.MigratorURL)
	if err != nil || v != upgradeFrom {
		t.Fatalf("Vorversion: v=%d err=%v", v, err)
	}
	if err := dbadmin.Migrate(bg, e.MigratorURL, nil); err != nil {
		t.Fatal(err)
	}
	v, err = dbadmin.CurrentVersion(bg, e.MigratorURL)
	if err != nil || v != latestVersion {
		t.Fatalf("nach Upgrade: v=%d err=%v", v, err)
	}
	// Ein zweiter Lauf ändert nichts.
	if err := dbadmin.Migrate(bg, e.MigratorURL, nil); err != nil {
		t.Fatal(err)
	}
	viol, err := schemacheck.Check(bg, e.Migrator)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range viol {
		t.Error(x)
	}
}

func TestBootstrapIsIdempotentAndReHardensRoles(t *testing.T) {
	e := dbtest.New(t)
	defer dbtest.LockRoles(t)()
	conn, err := pgx.Connect(bg, e.SuperURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(bg)

	// Jemand hat die Laufzeitrolle aufgeweicht ...
	for _, q := range []string{
		"ALTER ROLE daemonica_app BYPASSRLS", "GRANT daemonica_owner TO daemonica_app",
		"ALTER ROLE daemonica_worker BYPASSRLS INHERIT", "GRANT daemonica_system TO daemonica_worker",
	} {
		if _, err := conn.Exec(bg, q); err != nil {
			t.Fatal(err)
		}
	}
	// ... Bootstrap stellt den sicheren Zustand wieder her.
	if err := dbadmin.Bootstrap(bg, conn); err != nil {
		t.Fatal(err)
	}
	if err := dbadmin.Bootstrap(bg, conn); err != nil {
		t.Fatalf("zweiter Bootstrap-Lauf: %v", err)
	}
	viol, err := schemacheck.Check(bg, e.Migrator)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range viol {
		t.Error(x)
	}
}

func TestNoAutomaticMigrationForAppRole(t *testing.T) {
	// Die Laufzeitrolle kann keine Migrationen ausführen (kein CREATE).
	e := dbtest.New(t)
	if err := dbadmin.Migrate(bg, e.AppURL, nil); err == nil {
		// Migrate mit aktuellem Stand wäre ein No-op; prüfen, dass die App
		// die Versionstabelle nicht einmal lesen darf.
		var n int
		if err := e.App.QueryRow(bg, "SELECT count(*) FROM meta.goose_db_version").Scan(&n); err == nil {
			t.Fatal("Laufzeitrolle darf die Versionstabelle lesen")
		}
	}
}
