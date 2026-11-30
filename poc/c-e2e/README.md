# PoC C Ende-zu-Ende – Agent-Befehle aus PostgreSQL über gRPC/WebSocket

**Status:** abgeschlossen für den geplanten Umfang.
**Bezug:** ADR-0008 (Accepted), ADR-0011 (Accepted), ADR-0022 (Proposed), O-017, R-012, R-014, R-020, CLAUDE.md Abschnitt 3 und 7.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

PoC C hat die Befehlswarteschlange in PostgreSQL geprüft, PoC B den Transport zum Agent. Offen war, ob beides zusammen hält: Ein Befehl wird im Mandantenkontext eingestellt, über gRPC oder WebSocket an einen echten Rust-Agent zugestellt, genau einmal ausgeführt, und sein Ergebnis landet in der Datenbank. Das muss auch dann stimmen, wenn das Gerät offline ist, die Verbindung mitten in der Rückmeldung abbricht oder der Befehl abläuft.

## 2. Aufbau

```
Portal (daemonica_app, signierter Mandantenkontext)
   └─ INSERT q.agent_commands ──► Trigger ──► NOTIFY daemonica_agent_commands
                                                    │
Gateway ◄──── LISTEN (pgstore.Listen) ──────────────┘
   Hub (PoC B) ── Store-Schnittstelle ── pgstore (PostgreSQL, RLS)
   │
   └─ gRPC / WebSocket + mTLS ──► Rust-Agent (PoC B)
```

- **Store-Schnittstelle** (`../b-agent-comm/server/gateway/store.go`): `SessionStarted`, `Due`, `Result`. Der Hub aus PoC B wurde darauf umgestellt. Die Transporttests aus PoC B laufen weiter mit einem Speicher-Store.
- **PostgreSQL-Store** (`pgstore/pgstore.go`): nutzt die Funktionen `Fetch` und `Report` aus PoC C. Mandant und Gerät kommen ausschließlich aus dem verifizierten Gerätezertifikat. Jede Abfrage läuft im signierten Mandantenkontext (ADR-0022) als `daemonica_app` unter RLS.
- **Sofortige Zustellung:** Ein Trigger sendet bei jedem neuen Befehl `NOTIFY` mit Mandanten- und Geräte-ID, ohne den Inhalt. Das Gateway hört mit einer eigenen Verbindung zu und weckt die Sitzung des Geräts. Als Sicherheitsnetz fragt jede Sitzung zusätzlich regelmäßig nach (`PollInterval`, Standard 5 s).
- **Neue Sitzung:** Zugestellte, aber unbestätigte Befehle werden sofort wieder fällig (`SessionStarted`), nicht erst nach `ack_timeout`.
- **Enrollment** legt das Gerät im Mandanten des Tokens an (`Enroller.Register`). Ohne diesen Eintrag wird kein Zertifikat ausgestellt.
- **Agent-Erweiterungen** (`../b-agent-comm/agent/src/main.rs`):
  - meldet nach jedem Verbindungsaufbau alle noch unbestätigten Ergebnisse erneut;
  - führt abgelaufene Befehle nicht aus (zweite Schutzschicht nach dem Server).
- **Migration 00003** (`migrations/`): `INSERT` auf `q.devices` für die App-Rolle (RLS `WITH CHECK` begrenzt auf den Kontextmandanten) und der NOTIFY-Trigger. Die Migrationen 00001 und 00002 kommen unverändert aus `../c-job-queue/migrations`.

**Befehlsstatus Ende-zu-Ende:**

| Ablauf | Status in der DB |
| --- | --- |
| Gerät online, Ergebnis kommt an | `queued → delivered → succeeded` |
| Gerät offline, Befehl läuft vor der Verbindung ab | `queued → expired`; der Agent sieht ihn nie |
| Vor der Zustellung abgebrochen | `cancelled`; wird nie zugestellt |
| Zugestellt, Rückmeldung verloren, Verbindung neu | `delivered` → sofort erneut zugestellt → Agent führt **nicht** erneut aus, meldet das gespeicherte Ergebnis → `succeeded` |
| Zugestellt, Rückmeldung bis zum Ablauf verloren | `delivered → unknown`; nach Wiederverbindung meldet der Agent das Ergebnis nach → `succeeded`; keine neue Zustellung |

## 3. Technologien und Abhängigkeiten

Keine neuen Abhängigkeiten. Verwendet werden die Module aus PoC A (`tenantctx`), PoC B (Gateway, Rust-Agent) und PoC C (`queue`), eingebunden per `replace`, sowie pgx v5.13.0 (MIT) und Goose v3.30.2 (MIT, nur Test-Harness). Lizenzen und Kosten siehe die README-Dateien der drei PoCs.

## 4. Ausführen

**Voraussetzungen:** wie PoC A (PostgreSQL 16 mit Superuser-Zugang, siehe `../a-tenant-context/README.md`) und wie PoC B (Go ≥ 1.24, Rust stable; unter Windows die „Build Tools for Visual Studio“).

PostgreSQL wie in PoC A per Docker starten, in PowerShell im Ordner `poc/a-tenant-context` (ein beliebiges lokales Testpasswort wählen):

```powershell
$env:POC_PG_PASSWORD = "<selbst gewähltes Testpasswort>"
docker compose up -d
```

Dann im Ordner `poc/c-e2e`:

```powershell
$env:POC_ADMIN_URL = "postgres://postgres:$($env:POC_PG_PASSWORD)@127.0.0.1:55432/postgres?sslmode=disable"
go test -count=1 -v ./...
```

Der Test baut den Rust-Agent automatisch (`cargo build` in `../b-agent-comm/agent`). Er legt die Datenbank `poc_c_e2e` neu an und entfernt dabei die Test-Datenbanken der anderen PoCs, weil die Rollen clusterweit sind. Ohne `POC_ADMIN_URL` werden die Tests übersprungen. Laufzeit ca. 10 Sekunden.

## 5. Ergebnisse (2026-11-30)

Umgebung: Linux-Cloud-Container, PostgreSQL 16, Go 1.26.0, Rust 1.97.0. Drei vollständige Läufe, alle grün.

| Test | Prüft | Ergebnis |
| --- | --- | --- |
| `TestEndToEnd/{grpc,ws}/enrollment registers device` | Gerät wird beim Enrollment im Mandanten des Tokens angelegt | PASS / PASS |
| `TestEndToEnd/{grpc,ws}/online …NOTIFY` | neuer Befehl wird ohne Polling zugestellt (Polling im Test auf 1 min), ausgeführt, Ergebnis in der DB, genau 1 Zustellung. Einstellen bis Ergebnis in der DB: 16–20 ms lokal | PASS / PASS |
| `TestEndToEnd/{grpc,ws}/lost result` | Rückmeldung verloren, Verbindung gekappt → sofortige Neuzustellung (2 Zustellungen), 1 Ausführung, `succeeded` | PASS / PASS |
| `TestOfflineQueueExpiryAndCancel` | Gerät offline: gültiger Befehl wird nach Wiederverbindung ausgeführt; abgelaufener (`expired`) und abgebrochener (`cancelled`) Befehl erreichen den Agent nie | PASS |
| `TestUnknownResolvedByLateResult` | Befehl läuft nach Ausführung ohne Rückmeldung ab → `unknown`; Agent meldet nach Wiederverbindung nach → `succeeded`, keine neue Zustellung, 1 Ausführung | PASS |
| `TestStoreTenantIsolation` | Identität von Mandant A (auch mit Geräte-ID von B) erhält keine Befehle von B und kann deren Ergebnis nicht setzen; Befehl von B bleibt unverändert. Gerät für fremden Mandanten anlegen → RLS-Fehler. Ungültige IDs (u. a. SQL-Fragment) → abgelehnt ohne DB-Fehler | PASS |

Zusätzlich nach den Änderungen erneut grün: alle Tests von PoC A, PoC B (inklusive neuem Contract-Test „abgelaufener Befehl wird vom Agent nicht ausgeführt“ über beide Transporte) und PoC C.

**Mutationstests** (jeweils Schutz entfernt, Test muss fehlschlagen):

| Entfernt | Ergebnis |
| --- | --- |
| Sofortige Neuzustellung bei neuer Sitzung (`SessionStarted`) | `TestEndToEnd/…/lost result` schlägt fehl |
| Wecken der Sitzung durch NOTIFY | `TestEndToEnd/…/online` schlägt fehl |
| Prüfung der Befehls-ID auf UUID-Format | `TestStoreTenantIsolation/malformed ids` schlägt fehl |

## 6. Befunde während des PoC

1. **Neuzustellung braucht ein Sitzungsereignis.** Mit nur `ack_timeout` (PoC C) würde ein Befehl nach einem Verbindungsabbruch erst nach 30 s erneut zugestellt. Die neue Sitzung macht ihn sofort wieder fällig. Doppelte Ausführung verhindert weiterhin der Agent.
2. **`unknown` lässt sich oft auflösen.** Weil der Agent unbestätigte Ergebnisse nach dem Verbindungsaufbau erneut meldet, wird ein `unknown` zu `succeeded` oder `failed`, sobald das Gerät wieder online ist. Ohne diese Agent-Funktion bliebe der Status dauerhaft ungewiss.
3. **`LISTEN` ist nicht rechtegeschützt** (neu R-024). In PostgreSQL kann jede verbundene Rolle jeden Kanal abhören. Die Benachrichtigung enthält deshalb keinen Befehlsinhalt, aber Mandanten- und Geräte-IDs.
4. **Geräteuhr** (neu R-025). Die Ablaufprüfung im Agent hängt von dessen Uhr ab. Die maßgebliche Kontrolle bleibt der Server, der abgelaufene Befehle nie ausliefert.

## 7. Grenzen und offene Fragen

- **Skalierung nicht gemessen.** Jede Sitzung fragt bei NOTIFY und alle `PollInterval` einzeln die Datenbank ab. Bei 10.000 Geräten wären das bei 5 s rund 2.000 Abfragen pro Sekunde allein durch Polling. Ob gebündelte Abfragen, ein längeres Intervall oder eine andere Verteilung nötig sind, klärt PoC F (Lastmodell).
- **Mehrere Gateway-Instanzen** nicht getestet. NOTIFY erreicht alle Instanzen; das passt, ist aber nicht geprüft. Die Widerrufsliste ist weiterhin nur im Speicher (siehe PoC B).
- **Datenbankausfall** nicht getestet. Verhalten im Code: Sitzungsstart schlägt fehl und wird geschlossen, der Agent verbindet neu; ein nicht speicherbares Ergebnis wird nicht bestätigt und später erneut gemeldet.
- **`not_before` in der Zukunft** löst kein eigenes NOTIFY aus; solche Befehle kommen erst mit dem nächsten Polling.
- **Prioritäten** werden in der Reihenfolge der Abfrage berücksichtigt, aber nicht gesondert getestet. Abbruch eines bereits zugestellten Befehls auf dem Gerät ist nicht umgesetzt.
- **Ablage auf dem Agent** (ausgeführte Befehle, Schlüssel) ist weiterhin eine Datei ohne Größenbegrenzung und Manipulationsschutz; Thema von PoC D.
- **Nicht ausgeführt (`NOT RUN`):** govulncheck, cargo-audit, staticcheck, Secret-Scanner, Test unter Windows. Ausgeführt: `go vet`, `gofmt`, `cargo clippy` ohne Warnungen, `cargo fmt`.
