# Server (Go)

Modularer Monolith (ADR-0004). Stand: Phase 1, M4.

## Tests

```bash
go test -race ./...
```

Die Datenbank-Integrationstests (`internal/db/dbtests`) brauchen eine **Wegwerf**-PostgreSQL-Instanz (16 oder neuer) und deren Superuser-URL:

```bash
export DAEMONICA_TEST_PG_URL='postgres://postgres:<passwort>@127.0.0.1:5432/postgres?sslmode=disable'
go test -race ./internal/db/...
```

Ohne diese Variable werden sie übersprungen; die CI setzt zusätzlich `DAEMONICA_TEST_REQUIRE_DB=1`, damit sie dort nie still entfallen. Die Tests legen clusterweite Rollen `daemonica_*` an und ändern deren Passwörter. **Nie gegen eine produktive Instanz ausführen.**

## Datenbankbefehle

Siehe `daemonica-server db` und `docs/architecture/TENANT_CONTEXT.md`. Verbindungsdaten kommen aus Umgebungsvariablen (`DAEMONICA_DB_SUPERUSER_URL`, `DAEMONICA_DB_MIGRATOR_URL`), nicht aus Argumenten.

## Hintergrundverarbeitung

`daemonica-server worker` führt interne Jobs, die Outbox und die Wartung aus. Konfiguration und Grenzen: `docs/architecture/AUDIT_JOBS_OUTBOX.md`.

## sqlc

Abfragen in `internal/db/queries/`, Konfiguration in `sqlc.yaml`. Nach Änderungen `sqlc generate` ausführen und den erzeugten Code mit einchecken.
