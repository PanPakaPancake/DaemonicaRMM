# PoC A – Manipulationsresistenter Tenant-Kontext

**Status:** abgeschlossen, Ergebnis als Vorschlag in [ADR-0022](../../docs/adr/ADR-0022-signed-tenant-context.md) (Proposed).
**Bezug:** O-001, R-001, ADR-0006, CLAUDE.md Abschnitt 3.
**Art:** Prototyp. Kein Produktcode. Nicht ungeprüft übernehmen.

## 1. Problem

PostgreSQL Row Level Security (RLS) filtert Zeilen anhand einer Bedingung. Die übliche Lösung setzt die Tenant-ID in eine Sessionvariable (`set_config('app.tenant_id', ...)`) und die Policy vergleicht damit. Diese Variable kann aber **jeder** Datenbankbenutzer frei setzen. Eine einzige SQL-Injection im Backend würde reichen, um Daten eines anderen Mandanten zu lesen oder zu ändern.

## 2. Warum relevant

Mandantentrennung ist laut CLAUDE.md die höchste Schutzpriorität. ADR-0006 verlangt ausdrücklich einen Prototyp mit Negativtests, bevor RLS produktiv implementiert wird, und verbietet eine frei setzbare Sessionvariable als alleinigen Sicherheitsanker.

## 3. Aufbau

Zwei Varianten mit identischen Tabellen (`tenants`, `devices`, `jobs`) in getrennten Schemas:

| Variante | Schema | Funktionsweise |
| --- | --- | --- |
| V1 – naiv | `v1` | Policy vergleicht `tenant_id` mit `current_setting('daemonica.tenant_id')`. Dient nur als Basislinie. |
| V2 – signiert | `v2` | Backend setzt `daemonica.ctx = v1.<key_id>.<payload>.<hmac>`. Payload = Mandantenliste, Backend-PID der DB-Verbindung, Ablaufzeit. Die Policy ruft `ctx.allowed_tenants()` auf. Diese `SECURITY DEFINER`-Funktion prüft HMAC-SHA256, PID und Ablauf mit einem Schlüssel, den die Laufzeitrolle nicht lesen kann. |

Gemeinsam für beide:

- Rollen: `daemonica_owner` (besitzt Tabellen, kein Login), `daemonica_ctx` (besitzt Schlüssel und Prüffunktion, kein Login), `daemonica_migrator` (führt Goose-Migrationen aus), `daemonica_app` (Laufzeit, nur DML). Keine Rolle ist Superuser oder hat `BYPASSRLS`.
- `ENABLE` und `FORCE ROW LEVEL SECURITY`, Policies mit `USING` und `WITH CHECK`.
- Composite Primary/Foreign Keys mit `tenant_id`.
- Kontext wird ausschließlich transaktionslokal gesetzt (`set_config(..., true)`), siehe `tenantctx/tenantctx.go`.

Eine dritte Variante (Kontext nur über eine `SECURITY DEFINER`-Setterfunktion in eine Temp-Tabelle schreiben) wurde nur auf Papier bewertet und nicht gebaut: Sie braucht Temp-Tabellen pro Verbindung, die wir der Laufzeitrolle gerade verbieten, und bringt gegenüber V2 keinen zusätzlichen Schutz gegen das betrachtete Angriffsmodell.

## 4. Technologien und Abhängigkeiten

| Komponente | Version | Lizenz | Zweck |
| --- | --- | --- | --- |
| PostgreSQL | getestet 16.15; Compose-Datei nutzt 17.6 | PostgreSQL License | Datenbank |
| pgcrypto (PostgreSQL-Contrib) | mit PostgreSQL | PostgreSQL License | HMAC in der Datenbank |
| Go | 1.26.0 | BSD-3-Clause | Testharness |
| github.com/jackc/pgx/v5 | v5.13.0 | MIT | DB-Treiber, Pool |
| github.com/pressly/goose/v3 | v3.30.2 | MIT | Migrationen |
| Transitiv einkompiliert: puddle/v2, pgpassfile, pgservicefile, mfridman/interpolate, go.uber.org/multierr, golang.org/x/sync, golang.org/x/text | siehe `go.mod` | MIT bzw. BSD-3-Clause | |

Alle einkompilierten Abhängigkeiten sind kostenlos, quelloffen und mit AGPL-3.0-only kompatibel. Hinweis: Goose zieht in `go.mod`/`go.sum` viele weitere Module (Treiber für MySQL, ClickHouse, MSSQL, YDB usw.) als *Modulgraph* mit, die nicht einkompiliert werden. Für das Produkt ist zu klären, ob Goose als Bibliothek oder als separates CLI im Migrationscontainer genutzt wird (Auswirkung auf SBOM-Umfang).

## 5. Ausführen

**Voraussetzungen:** Docker (Docker Desktop unter Windows) und Go ≥ 1.24 (lädt 1.26 automatisch nach).

Alle Befehle in PowerShell im Ordner `poc/a-tenant-context`:

```powershell
$env:POC_PG_PASSWORD = "ein-beliebiges-wegwerfpasswort"
docker compose up -d
$env:POC_ADMIN_URL = "postgres://postgres:$($env:POC_PG_PASSWORD)@127.0.0.1:55432/postgres?sslmode=disable"
go test -count=1 -v ./...
# optional, ca. 20 s, legt 2 Mio. Zeilen an:
$env:POC_PERF = "1"; go test -count=1 -run Perf -v ./...
docker compose down -v
```

Die Tests legen pro Lauf eine frische Datenbank `poc_tenant_ctx`, Rollen mit zufälligen Passwörtern und einen zufälligen HMAC-Schlüssel an. Ohne `POC_ADMIN_URL` werden die Integrationstests übersprungen.

## 6. Ergebnisse (2026-11-30)

Umgebung: Linux-Cloud-Container, PostgreSQL 16.15 lokal (Docker-Hub-Pull war rate-limitiert), Go 1.26.0, pgx v5.13.0, Goose v3.30.2.

| Test | Prüft | Ergebnis |
| --- | --- | --- |
| `TestRuntimeRoleHasNoBypass` | Laufzeitrolle: kein Superuser, kein BYPASSRLS, keine Rollenmitgliedschaft | PASS |
| `TestRuntimeRoleCannotEscalate` | Schlüsseltabelle lesen, `SET ROLE`, RLS abschalten, Policy löschen, Prüffunktion ersetzen, Objekte/Temp-Tabellen anlegen, HMAC direkt aufrufen – alles abgewiesen (11 Fälle) | PASS |
| `TestV2NoContextSeesNothing` | Ohne Kontext 0 Zeilen in allen Tabellen und der View; INSERT scheitert | PASS |
| `TestV2SeesOnlyOwnTenant` | SELECT, WHERE auf fremde ID, JOIN, CROSS JOIN ohne tenant_id, View | PASS |
| `TestV2CrossTenantWritesFail` | UPDATE/DELETE fremder Zeilen: 0 betroffen; INSERT mit fremder ID, Zeile in fremden Mandanten verschieben: abgewiesen | PASS |
| `TestV2CompositeFKBlocksCrossTenantReference` | Job von A auf Gerät von B: FK-Verletzung | PASS |
| `TestV2MultiTenantTechnician` | Kontext mit A+B sieht beide, nicht C | PASS |
| `TestV2OwnerIsAlsoSubjectToRLS` | `FORCE RLS` greift auch für den Tabellenbesitzer | PASS |
| `TestV2ForgedContextIsRejected` | Simulierte SQL-Injection: nackte ID, falscher Schlüssel, unbekannte Key-ID, Token einer anderen Verbindung, abgelaufen, manipulierte Mandantenliste, Müll, falsches Format (8 Fälle) – alle mit Fehler abgewiesen | PASS |
| `TestV2ContextDoesNotLeakAcrossPooledTransactions` | 1.000 Transaktionen, 50 parallel, 10 Pool-Verbindungen, wechselnde Mandanten und ohne Kontext | PASS |
| `TestV2SessionLevelSetDoesNotSurviveIntoNextTx` | Versehentlich sessionweit gesetzter Kontext verfällt nach Ablaufzeit | PASS |
| `TestV1IsolationWorksForHonestCode` | V1 trennt, solange niemand die Variable ändert | PASS |
| `TestV1IsBypassedBySQLInjection` | **Erwartete Schwachstelle bestätigt:** V1 gibt nach `set_config`-Injection Daten von Mandant B preis | PASS (= Schwachstelle nachgewiesen) |

**Mutationstest:** Prüfung von Signatur und Verbindungsbindung in `ctx.allowed_tenants()` testweise entfernt → 4 der 8 Fälschungstests schlagen fehl. Die Tests erkennen also, wenn die Schutzfunktion fehlt.

**Overhead** (`TestPerfOverhead`, 1.000 Mandanten × 1.000 Geräte, 500 Wiederholungen, gemessen inkl. BEGIN/Kontext setzen/COMMIT):

| Abfrage | ohne RLS (Superuser) | V1 naiv | V2 signiert |
| --- | --- | --- | --- |
| 1.000 Geräte eines Mandanten zählen, Median | 0,59 ms | 0,51 ms | 0,51 ms |
| Einzelnes Gerät, Median | 0,33 ms | 0,52 ms | 0,71 ms |
| Einzelnes Gerät, p95 | 0,60 ms | 0,80 ms | 1,02 ms |

Der Mehraufwand von V2 liegt bei etwa 0,2 ms pro Transaktion (ein zusätzlicher Roundtrip für `set_config` plus HMAC-Prüfung). `EXPLAIN` zeigt, dass die Prüffunktion als *InitPlan* einmal pro Tabellenreferenz und Abfrage läuft, nicht pro Zeile, und der Index auf `tenant_id` genutzt wird. Die Messung lief in einer geteilten Cloud-Umgebung und ist nur als Größenordnung zu verstehen.

## 7. Grenzen und offene Fragen

- **Kein Schutz gegen Kompromittierung des Backends selbst.** Wer Code im Backend-Prozess ausführt, hat den HMAC-Schlüssel. V2 schützt gegen SQL-Injection, nicht gegen RCE.
- **Schlüssel liegt auch in der Datenbank.** Ein DB-Superuser oder jemand mit Zugriff auf ein Datenbank-Backup kann Kontexte fälschen. Er hat aber ohnehin alle Daten. Schlüsselrotation (`key_id`, `active`) ist im Schema vorbereitet, aber nicht getestet.
- **Bindung an die Backend-PID** setzt voraus, dass zwischen Backend und PostgreSQL kein Transaktions-Pooler (z. B. PgBouncer im Transaction-Mode) sitzt. Laut DEPLOYMENT.md ist keiner vorgesehen; bei späterem Einsatz muss die Bindung neu bewertet werden.
- **Systemprozesse ohne Mandantenbezug** (Retention-Jobs, Partitionierung, mandantenübergreifende Reports für den MSP-Admin) brauchen einen eigenen, ausdrücklich definierten Weg. Nicht untersucht.
- **Zeichenkettenvergleich der Signatur** ist nicht zeitkonstant. Ein Timing-Angriff über SQL ist praktisch kaum ausnutzbar, sollte aber im Security Review betrachtet werden.
- **Partitionierte Tabellen** (Monitoring-Zeitreihen) wurden nicht getestet.
- **sqlc** wurde nicht eingesetzt; die Abfragen sind Testcode. Für das Produkt ist zu prüfen, dass sqlc-generierter Code nur über `InTx` läuft.
- **Nicht ausgeführt (`NOT RUN`):** `docker compose`-Variante mit PostgreSQL 17 (Docker Hub rate-limitiert), `govulncheck`, `staticcheck`, Secret-Scanner. `go vet` und `gofmt`: ausgeführt, ohne Befund.
