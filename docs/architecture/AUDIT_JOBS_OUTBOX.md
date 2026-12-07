# Audit-Log, Outbox und interne Jobs

**Stand:** 2026-12-06 (Phase 1 / M4)
**Bezug:** ADR-0011 (PostgreSQL als Queue), ADR-0022 (Tenant-Kontext), PoC C, `TENANT_CONTEXT.md`, R-012, R-014, R-031
**Code:** Migrationen `server/internal/db/migrations/00003_audit.sql`, `00004_outbox.sql`, `00005_jobs.sql`; Pakete `server/internal/audit`, `internal/outbox`, `internal/jobs`; Befehl `daemonica-server worker`

Drei logisch getrennte Bausteine, alle in PostgreSQL und alle mandantengetrennt per RLS. Die Agent-Befehlsqueue (M7) wird ein vierter, eigener Baustein und nutzt diese Tabellen nicht.

## 1. Rollen

| Rolle | Darf |
| --- | --- |
| `daemonica_app` (HTTP-API) | Audit-Einträge anhängen und lesen, Events veröffentlichen, Jobs einstellen und lesen, jeweils nur im signierten Tenant-Kontext |
| `daemonica_worker` (neu, `daemonica-server worker`) | wie oben, dazu Event-Inhalte lesen und die Inbox führen; Jobs und Events abholen und abschließen **nur** über `sys`-Funktionen |
| `daemonica_system` (kein Login) | besitzt die `sys`-Funktionen; enge Policies nur auf den Queue-Tabellen; sieht keine Nutzdaten (Spaltenrechte ohne `payload`) |

Keine Laufzeitrolle darf Mitglied einer anderen Rolle sein, keine hat `BYPASSRLS`. `schemacheck` prüft das jetzt für beide Laufzeitrollen. Die `sys`-Funktionen liefern nur IDs, Art und Lease-Token; den Inhalt liest der Worker danach im Tenant-Kontext des Eintrags.

## 2. Audit-Log

- **Nur anhängen.** Die Laufzeitrollen haben nur `INSERT` auf die fachlichen Spalten und `SELECT`. `UPDATE`, `DELETE` und `TRUNCATE` weist zusätzlich ein Trigger ab, auch für den Tabellenbesitzer.
- **Hash-Kette je Mandant.** Der Trigger `audit.chain_append` setzt Sequenznummer, ID, Zeitstempel, `prev_hash` und `hash = SHA-256(prev_hash ‖ kanonischer Inhalt)`. Werte des Aufrufers werden überschrieben. `audit.verify_chain(tenant)` bzw. `audit.Verify` erkennt geänderte Inhalte (`hash`), neu berechnete Hashes (`prev_hash` des Folgeeintrags), Lücken (`gap`) und einen nicht passenden Kettenkopf (`head`).
- **Mit der Änderung zusammen.** Einträge entstehen in derselben Transaktion wie die protokollierte Änderung. Rollt sie zurück, gibt es auch keinen Eintrag.
- **Keine Geheimnisse.** `audit.Append` weist Details mit Schlüsseln wie `password`, `token`, `secret`, `api_key`, `session`, `otp` ab (rekursiv), begrenzt Details auf 16 KiB und prüft alle Felder. `request_id` ist nur die serverseitige ID.
- **Felder:** Akteur (`user`, `service_account`, `agent`, `system` + ID), Aktion (`<modul>.<aktion>`), Ziel (Typ + ID), Ergebnis (`success`, `failure`, `denied`), Zeit, Request-ID, Details.

**Wichtig für Module:** Die Kette eines Mandanten wird über eine Zeilensperre auf seinen Kettenkopf geschrieben. Die Sperre gilt bis zum Ende der Transaktion. Audit-Einträge deshalb **am Ende** einer Transaktion schreiben und Transaktionen kurz halten, sonst warten andere Audit-Schreiber desselben Mandanten (gefunden beim Test des hängenden Workers).

**Grenzen (R-031, nicht akzeptiert):**
- Wer Superuser-Rechte hat, kann die neuesten Einträge **zusammen mit** dem Kettenkopf entfernen. Das erkennt nur ein Abgleich mit einer außerhalb der Datenbank gesicherten Kopie des Kettenkopfs (z. B. regelmäßiger Export, signiert). Geplant mit Backup/Export (M8 bzw. Betriebsdoku).
- Einträge ohne Mandantenbezug (z. B. Anmeldung eines MSP-Benutzers, Anlegen von Mandanten aus Sicht der Installation) brauchen eine eigene globale Kette. Sie kommt mit M5, wenn es Identitäten gibt.
- Aufbewahrung (Startwert laut `DATA_LIFECYCLE.md`: 12 Monate) und Export des Audit-Logs (ADR-0021) sind noch nicht umgesetzt; derzeit wird nichts gelöscht. Löschen alter Einträge muss mit der Hash-Kette vereinbar sein (z. B. Kettenkopf vor dem Abschneiden sichern).

## 3. Transactional Outbox

- `outbox.Publish` schreibt ein Event (`<modul>.<ereignis>`, JSON-Objekt ≤ 64 KiB) in derselben Transaktion wie die fachliche Änderung.
- Der Relay holt Events mit `sys.claim_outbox` ab (Lease mit Token, `FOR NO KEY UPDATE SKIP LOCKED`) und stellt sie allen registrierten Empfängern zu, deren Typfilter passt.
- **Mindestens einmal, aber je Empfänger höchstens eine Wirkung:** Je Empfänger läuft eine Transaktion im Tenant-Kontext des Events. Darin wird zuerst `events.inbox` (Empfänger, Event) eingetragen; gibt es den Eintrag schon, wird der Empfänger übersprungen. Wirkung und Inbox-Eintrag werden zusammen festgeschrieben.
- Fehlschlag eines Empfängers: erneute Zustellung mit exponentiellem Backoff (bis 1 h); bereits erfolgreiche Empfänger laufen dabei nicht erneut. Nach 25 Versuchen bleibt das Event als `dead` liegen (sichtbar, wird nach 30 Tagen gelöscht).
- Wirkungen außerhalb der Datenbank (E-Mail, Webhook) sind nur „mindestens einmal“; Empfänger geben dafür die Event-ID als Idempotenzschlüssel weiter.
- Abfrage per Polling (1 s). `LISTEN/NOTIFY` ist eine spätere Optimierung (E-14 erlaubt IDs in Benachrichtigungen).

## 4. Interne Jobs

- `jobs.Enqueue` stellt einen Job im Tenant-Kontext ein: Art (`<modul>.<aufgabe>`), Nutzdaten (JSON-Objekt, keine Geheimnisse), Priorität 0–1000, frühester Start, max. Versuche 1–100, optionaler Idempotenzschlüssel (je Mandant und Art eindeutig).
- Der Worker holt nur Arten ab, für die er einen Handler hat (`sys.claim_jobs`), und führt jeden Job in **einer** Transaktion mit dem Tenant-Kontext des Jobs aus: Nutzdaten lesen, Handler, `sys.complete_job` mit Lease-Token. Verliert der Worker die Lease, liefert `complete_job` `false`, und alles wird zurückgerollt (**Fencing**).
- **Heartbeat:** Während ein Handler läuft, verlängert der Worker die Lease alle Lease/3 (`sys.extend_job_lease`). Geht sie trotzdem verloren, wird der Handler abgebrochen (R-014).
- **Fehler:** erneuter Versuch mit exponentiellem Backoff und Zufallsanteil (1 s bis 1 h); nach `max_attempts` oder bei `jobs.Permanent(err)` sofort `dead`. Ein Panic im Handler zählt als Fehler und beendet den Worker nicht. Fehlertexte landen in `last_error` (max. 2000 Zeichen) und dürfen keine Geheimnisse enthalten.
- Abgestürzte Worker: Nach Ablauf der Lease gibt die Wartungsaufgabe `jobs.reap_expired_leases` den Job wieder frei.
- **Grenze:** Ein Tenant-Kontext ist 60 s gültig (ADR-0022). Ein Job darf deshalb höchstens etwa 60 s in seiner Transaktion arbeiten. Längere Arbeiten werden in mehrere Jobs oder Schritte mit eigenem Zwischenstand zerlegt.

## 5. Zeitgesteuerte Wartung

`jobs.schedules` enthält feste Aufgaben mit Intervall; es gibt keine frei konfigurierbaren Befehle. Jede fällige Aufgabe läuft auch bei mehreren Workern nur einmal je Intervall (`sys.claim_due_schedules`). Aufgaben rufen ausschließlich `sys`-Funktionen ohne Mandantenbezug auf.

| Aufgabe | Intervall | Wirkung |
| --- | --- | --- |
| `jobs.reap_expired_leases` | 30 s | Jobs mit abgelaufener Lease wieder freigeben bzw. `dead` |
| `jobs.purge_finished` | 1 h | erledigte Jobs nach 7 Tagen, `dead` nach 30 Tagen löschen |
| `events.purge` | 1 h | veröffentlichte Events nach 7 Tagen, `dead` nach 30 Tagen, Inbox nach 14 Tagen löschen |

Die Mindestwerte (1 Tag bzw. 7 Tage) erzwingen die `sys`-Funktionen selbst.

## 6. Betrieb

`daemonica-server worker` startet Job-Worker, Outbox-Relay und Wartungsplan. Konfiguration:

| Variable | Inhalt |
| --- | --- |
| `DAEMONICA_DB_WORKER_URL` | Verbindungs-URL **ohne** Passwort, Benutzer `daemonica_worker` |
| `DAEMONICA_DB_WORKER_PASSWORD_FILE` | Datei mit dem Passwort (Rechte 0600) |
| `DAEMONICA_CTX_KEY_FILE` | Schlüsseldatei des Tenant-Kontexts (Rechte 0600) |

Der Befehl verweigert den Start mit Passwort in der URL, mit für andere lesbaren Dateien und mit einer anderen oder zu mächtigen Datenbankrolle (z. B. Superuser). Das Passwort der Rolle setzt `daemonica-server db bootstrap` aus `DAEMONICA_DB_WORKER_PASSWORD_FILE`.

**Upgrade bestehender Installationen:** vor `db migrate` einmal `db bootstrap` ausführen, damit die Rolle `daemonica_worker` existiert. Ohne sie bricht Migration 00003 mit „role does not exist“ ab.

Die Einbindung in Docker Compose folgt mit M8.

## 7. Nachweise

Tests: `server/internal/audit`, `internal/jobs`, `internal/outbox`, `cmd/daemonica-server/worker_test.go`, `internal/db/dbtests`. Mutationstests (2026-12-06, lokal, jeweils wieder zurückgenommen):

| Mutation | Erkannt durch |
| --- | --- |
| Token-Prüfung in `sys.complete_job` entfernt | `TestStaleWorkerCannotCompleteAndItsEffectIsRolledBack` (2 Wirkungen) |
| `FOR NO KEY UPDATE SKIP LOCKED` in `sys.claim_jobs` entfernt | `TestJobsRunExactlyOnceUnderConcurrency` |
| Inbox-Prüfung im Relay entfernt | `TestRedeliveryAfterCrashIsDeduplicated` |
| Details nicht im Audit-Hash | `TestTamperingIsDetected` |
| Heartbeat abgeschaltet | `TestHeartbeatKeepsLongJobLeased` |
