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

## API-Server

`daemonica-server serve` (Standard) verbindet sich als `daemonica_app` und verweigert den Start mit einer anderen oder zu mächtigen Rolle. Konfiguration:

| Variable | Bedeutung |
| --- | --- |
| `DAEMONICA_DB_APP_URL` | Verbindungs-URL **ohne** Passwort, z. B. `postgres://daemonica_app@db:5432/daemonica` |
| `DAEMONICA_DB_APP_PASSWORD_FILE` | Datei mit dem Passwort (Rechte 0600) |
| `DAEMONICA_CTX_KEY_FILE` | Schlüsseldatei des Tenant-Kontexts (0600) |
| `DAEMONICA_PUBLIC_ORIGIN` | Adresse der Weboberfläche, z. B. `https://rmm.example.com` (CSRF-Prüfung) |
| `DAEMONICA_TRUSTED_PROXIES` | optional: CIDR-Liste der Reverse Proxys, deren `X-Forwarded-For` gilt |
| `DAEMONICA_SETUP_CODE_FILE` | optional: Datei für den Einrichtungscode (zusätzlich zum Log) |
| `DAEMONICA_SECRETS_KEYS` | **Pflicht:** Schlüsseldateien für verschlüsselt gespeicherte Geheimnisse (TOTP), z. B. `k1=/run/secrets/k1.key`. Mehrere durch Komma: der erste verschlüsselt, alle entschlüsseln (Schlüsselwechsel). |

Schlüsseldatei anlegen (einmalig, Rechte 0600, wird nie überschrieben):

```sh
daemonica-server secrets new-key /run/secrets/k1.key
```

Die Datei gehört in die Sicherung, aber nicht in dieselbe wie die Datenbank. Ohne sie lassen sich eingerichtete TOTP-Apps nicht mehr prüfen; Benutzer brauchen dann ihre Wiederherstellungscodes oder einen Admin-Reset (M5 Teil 3). Für einen Schlüsselwechsel einen neuen Schlüssel vorne in `DAEMONICA_SECRETS_KEYS` eintragen und den alten dahinter stehen lassen; ein automatisches Neu-Verschlüsseln alter Werte gibt es noch nicht.

Solange kein Benutzer existiert, steht ein Einrichtungscode im Log (`setup_code`), 60 Minuten gültig, danach ein neuer (D-06). Anmeldung und Sitzungen: `docs/adr/ADR-0024-identity-and-sessions.md`.

## Hintergrundverarbeitung

`daemonica-server worker` führt interne Jobs, die Outbox und die Wartung aus. Konfiguration und Grenzen: `docs/architecture/AUDIT_JOBS_OUTBOX.md`.

## sqlc

Abfragen in `internal/db/queries/`, Konfiguration in `sqlc.yaml`. Nach Änderungen `sqlc generate` ausführen und den erzeugten Code mit einchecken.
