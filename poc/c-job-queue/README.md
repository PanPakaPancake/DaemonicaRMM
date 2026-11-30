# PoC C – Persistente Job- und Befehlswarteschlange in PostgreSQL

**Status:** Datenbankteil abgeschlossen. Ende-zu-Ende über den echten Agent-Transport: siehe `../c-e2e/README.md`.
**Bezug:** ADR-0011 (Accepted), O-017, R-012, R-014, CLAUDE.md Abschnitt 2 und 7.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

ADR-0011 legt fest: PostgreSQL dient als Warteschlange für drei getrennte Domänen (Outbox, interne Jobs, Agent-Befehle), mit `SKIP LOCKED`, Leases, Idempotenz, Retry und Dead Letter. Offen war, ob das zusammen mit der Mandantentrennung aus PoC A funktioniert, und wie man doppelte Ausführung verhindert, wenn Worker abstürzen oder Agents die Verbindung verlieren.

## 2. Warum relevant

Ein doppelt ausgeführtes Skript auf einem Kundengerät oder ein verlorener Patch-Auftrag sind für ein RMM schwerwiegende Fehler. Gleichzeitig müssen Worker Aufträge *aller* Mandanten abholen, ohne dadurch RLS auszuhebeln.

## 3. Aufbau

| Domäne | Tabelle | Zustellung | Schutz gegen Doppelwirkung |
| --- | --- | --- | --- |
| Interne Jobs | `q.jobs` | Worker holt per `q.claim_jobs()` mit Lease und Fencing-Token | Wirkung und Abschluss in **derselben Transaktion**; abgelaufene Lease → `complete_job` liefert `false` → Rollback |
| Outbox | `q.outbox` | Publisher holt per `q.claim_outbox()`, bestätigt per `q.ack_outbox()` | at-least-once; Empfänger dedupliziert über `q.inbox` |
| Agent-Befehle | `q.agent_commands` | Gateway stellt im Mandantenkontext des Geräts zu; ohne Bestätigung erneut nach `ack_timeout` | Agent merkt sich ausgeführte Befehls-IDs und liefert bei erneuter Zustellung nur das gespeicherte Ergebnis |

**Rollen** (zusätzlich zu PoC A):

- `daemonica_worker` (Login): hat **keinen** direkten Zugriff auf die Queue-Tabellen. Er ruft nur Queue-Funktionen auf und führt jeden Job im signierten Kontext des jeweiligen Mandanten aus.
- `daemonica_queue` (kein Login): besitzt die `SECURITY DEFINER`-Queue-Funktionen. Nur diese Rolle hat eine RLS-Policy, die Queue-Zeilen aller Mandanten sieht (`queue_ops`), und nur auf den drei Queue-Tabellen.

Damit ist eine der offenen Fragen aus PoC A für Queues beantwortet: Mandantenübergreifende Systemarbeit läuft über eng begrenzte Funktionen, nicht über eine Rolle mit `BYPASSRLS`.

**Befehlsstatus:** `queued → delivered → succeeded | failed`, außerdem `expired` (nie zugestellt, abgelaufen), `unknown` (zugestellt, keine Rückmeldung bis Ablauf; Ausführung ungewiss) und `cancelled` (vorgesehen, nicht getestet). Ein verspätetes Ergebnis klärt `unknown` nachträglich.

## 4. Technologien und Abhängigkeiten

Wie PoC A: PostgreSQL, Go 1.26, pgx v5.13.0 (MIT), Goose v3.30.2 (MIT, nur Test-Harness). `tenantctx` wird per `replace` aus `../a-tenant-context` eingebunden. Bewusst **keine** Queue-Bibliothek (z. B. River, MPL-2.0): Die Agent-Befehle brauchen ein eigenes Statusmodell, und für interne Jobs reichen rund 150 Zeilen SQL. Ein Vergleich mit River bleibt für Phase 1 sinnvoll, falls Planung (Cron), Prioritätsklassen oder ein Admin-UI gebraucht werden.

## 5. Ausführen

Wie PoC A (siehe `../a-tenant-context/README.md`), im Ordner `poc/c-job-queue`:

```powershell
$env:POC_PG_PASSWORD = "ein-beliebiges-wegwerfpasswort"
docker compose up -d
$env:POC_ADMIN_URL = "postgres://postgres:$($env:POC_PG_PASSWORD)@127.0.0.1:55432/postgres?sslmode=disable"
go test -count=1 -v ./...
$env:POC_PERF = "1"; go test -count=1 -run Perf -v ./...   # optional, ca. 30 s
docker compose down -v
```

## 6. Ergebnisse (2026-11-30)

Umgebung: Linux-Cloud-Container mit 4 CPU-Kernen, PostgreSQL 16.15, Go 1.26.0.

| Test | Prüft | Ergebnis |
| --- | --- | --- |
| `TestWorkerHasNoDirectQueueAccess` | Worker kann Queue-Tabellen und Geräte weder lesen noch ändern | PASS |
| `TestAppCannotCallQueueFunctions` | App-Rolle kann Queue-Funktionen nicht aufrufen | PASS |
| `TestJobsProcessedExactlyOnceUnderConcurrency` | 1.200 Jobs, 2 Mandanten, 10 parallele Worker: jede Wirkung genau einmal und im richtigen Mandanten | PASS |
| `TestCrashedWorkerLeaseIsReapedAndRetried` | Abgestürzter Worker: Job bleibt bis Lease-Ablauf gesperrt, wird dann von einem anderen Worker erledigt (attempts = 2) | PASS |
| `TestStaleWorkerCannotCompleteAndItsEffectIsRolledBack` | Hängender Worker verliert die Lease; seine Wirkung wird zurückgerollt, nur die des neuen Workers zählt | PASS |
| `TestRetryWithBackoffThenDeadLetter` | Fehler → Retry mit Backoff → nach `max_attempts` Dead Letter mit letzter Fehlermeldung, kein weiteres Abholen | PASS |
| `TestIdempotentEnqueue` | Dreimal derselbe Idempotenzschlüssel → ein Job | PASS |
| `TestTenantCannotSeeOrEnqueueForeignJobs` | Mandant B sieht keine Jobs von A und kann keine für A anlegen | PASS |
| `TestOutboxIsAtomicAndConsumersDeduplicate` | Rollback der Fachtransaktion → kein Event; Publisher-Absturz vor ack → erneute Zustellung, vom Empfänger dedupliziert; nach ack keine Zustellung mehr | PASS |
| `TestOfflineAgentNeverReceivesExpiredCommands` | Offline-Agent erhält beim Wiederverbinden nur gültige Befehle; abgelaufene werden `expired` | PASS |
| `TestLostAckLeadsToRedeliveryButNotDoubleExecution` | Verbindungsabbruch nach Ausführung, vor Rückmeldung: erneute Zustellung erst nach `ack_timeout`, Agent führt nicht doppelt aus, doppelte Rückmeldung harmlos | PASS |
| `TestDeliveredButUnackedCommandBecomesUnknownOnExpiry` | Zugestellt, aber keine Rückmeldung bis Ablauf → `unknown`; verspätetes Ergebnis → `succeeded` | PASS |
| `TestGatewayCannotFetchForeignTenantCommands` | Agent von B mit Geräte-ID von A erhält nichts; Befehl von B an Gerät von A wird abgewiesen | PASS |

**Mutationstest:** Fencing-Prüfung in `q.complete_job` und `SKIP LOCKED`-Sperre in `q.claim_jobs` entfernt → zwei Tests schlagen fehl (Doppelausführung unter Last und Abschluss durch veralteten Worker). Die Tests erkennen also, wenn diese Schutzmechanismen fehlen.

**Durchsatz** (`TestPerfThroughput`, 20.000 Jobs, Wirkung = ein INSERT im Mandantenkontext):

| Worker | Batch | Dauer | Jobs/s |
| --- | --- | --- | --- |
| 1 | 10 | 18,9 s | ca. 1.060 |
| 10 | 10 | 4,5 s | ca. 4.470 |
| 20 | 25 | 3,6 s | ca. 5.530 |

Jeder Job kostet derzeit zwei Transaktionen (Abholen und Ausführen). Die Zahlen sind eine Größenordnung für eine 4-Kern-Umgebung und keine Kapazitätszusage.

## 7. Befund während des PoC

`FOR UPDATE SKIP LOCKED` **überspringt Jobs, auf die ein noch laufender Worker per Fremdschlüssel verweist** (FK-Prüfung setzt `FOR KEY SHARE`, das mit `FOR UPDATE` kollidiert). Ein hängender Worker hätte dadurch die Übernahme seines Jobs blockiert. Lösung: `FOR NO KEY UPDATE SKIP LOCKED`. Diese Regel sollte in die Entwicklungsrichtlinien für alle Queue-Abfragen.

## 8. Grenzen und offene Fragen

- **At-least-once für externe Wirkungen:** Nur Wirkungen in derselben PostgreSQL-Transaktion sind genau einmal. E-Mails, Webhooks oder Agent-Aktionen brauchen Idempotenzschlüssel beim Empfänger. Job-Handler müssen idempotent geschrieben werden.
- **Agent-seitige Deduplizierung** ist hier im Speicher simuliert. Im echten Agent muss die Liste ausgeführter IDs persistent, manipulationsgeschützt und begrenzt sein (Aufbewahrung mindestens bis Ablauf des Befehls). Gehört zu PoC D.
- **Lange Jobs:** Lease-Verlängerung (Heartbeat) ist nicht umgesetzt. Bezug R-014.
- **Abbruch laufender Befehle** (`cancelled`), Prioritätsklassen und `not_before`-Planung sind im Schema vorgesehen, aber nicht getestet.
- **Benachrichtigung statt Polling** (`LISTEN/NOTIFY`) nicht untersucht; Worker fragen derzeit aktiv ab.
- **Aufräumen/Retention** erledigter Jobs, Events und Befehle sowie Tabellen-Bloat unter Dauerlast: nicht untersucht (Lasttest in PoC F).
- **Wartungsfunktionen** (`reap_expired_leases`, `expire_commands`) müssen regelmäßig laufen; wer sie auslöst, ist offen.
- **Nicht ausgeführt (`NOT RUN`):** Docker-Compose-Variante mit PostgreSQL 17, govulncheck, staticcheck, Secret-Scanner. `go vet` und `gofmt`: ausgeführt, ohne Befund.
