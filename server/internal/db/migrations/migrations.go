// Package migrations enthält die SQL-Migrationen (Goose, SQL-first).
//
// Migrationen laufen nur über `daemonica-server db migrate` mit der Rolle
// daemonica_migrator, nie automatisch beim Start der Anwendung (CLAUDE.md
// Abschnitt 2). Jede neue mandantengebundene Tabelle braucht in derselben
// Migration RLS (ctx.apply_tenant_rls), Grants, Indizes und Cross-Tenant-Tests.
package migrations

import "embed"

// FS enthält alle Migrationsdateien.
//
//go:embed *.sql
var FS embed.FS
