# PoC F – Lastmodell und Lastsimulator

**Status:** erster Durchlauf abgeschlossen. Die Zahlen sind Messwerte auf **einem** gemeinsam genutzten Cloud-Container, keine Kapazitätszusage.
**Bezug:** R-011, R-012, ADR-0003, ADR-0008, ADR-0011, QUALITY_STRATEGY.md („Performance-Nachweise“), SYSTEM_ARCHITECTURE.md.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

Das Produkt nennt 10.000 Geräte als Architektur- und Lasttestziel. QUALITY_STRATEGY.md verlangt, dass ein Lasttest mehr variiert als nur die Gerätezahl: gleichzeitig verbundene Agents, Heartbeats, Messwerte, Batchgrößen, die Job-Queue und den Sturm nach einem Ausfall. Offen war:
- ob der Weg aus PoC B und C (Gateway, signierter Mandantenkontext, RLS, PostgreSQL-Queue) grundsätzlich in diese Größenordnung passt;
- wo zuerst die Grenzen liegen.

## 2. Aufbau

- **Simulator** (`cmd/loadsim`): Ein Prozess simuliert N Agents. Jeder Agent:
  - erzeugt einen eigenen Schlüssel und holt sich per Enrollment-Token ein eigenes Zertifikat;
  - hält eine eigene TCP/TLS-1.3-Verbindung mit mTLS über gRPC;
  - sendet Heartbeats mit zufälligem Versatz und beantwortet Befehle;
  - verbindet sich nach einem Abbruch neu, mit exponentiellem Backoff und Full Jitter.

  Das entspricht dem Protokoll des Rust-Agents aus PoC B. Der Simulator ist in Go geschrieben, damit 10.000 Agents in einen Prozess passen.
- **Gateway:** Hub aus PoC B mit dem PostgreSQL-Store aus PoC C Ende-zu-Ende (signierter Mandantenkontext, RLS, NOTIFY).
- **Messwerte** (`migrations/00004_telemetry.sql`): Tabelle `tm.metrics`, nach Tagen partitioniert (natives Range-Partitioning). Sie hat RLS mit `USING` und `WITH CHECK`, `FORCE`, einen Composite-FK auf das Gerät und einen Index `(tenant_id, device_id, ts)`. Das ist ein Lastmodell, kein beschlossenes Datenmodell.
- **Messung:** Gateway-CPU über `getrusage`, Gateway-Speicher über die Go-Laufzeit, DB-Abfragen über einen zählenden Store-Wrapper. Die Befehlslatenz wird in der DB gemessen, als `finished_at − created_at`.

## 3. Lastmodell

Die Zahlen unten sind **Annahmen**, abgeleitet aus den Projektdokumenten. Sie sind keine Produktentscheidung und müssen für ein reales MSP-Profil bestätigt werden.

| Parameter | Referenzprofil „10.000“ | Quelle / Begründung |
| --- | --- | --- |
| Registrierte Geräte | 10.000 | PRODUCT_REQUIREMENTS.md |
| Gleichzeitig online | 80 % = 8.000 Sitzungen | Annahme (Arbeitsplätze teils aus) |
| Heartbeat-Intervall | 30 s → 267 Nachrichten/s | Annahme; Hub erkennt tote Sitzungen nach 3 Intervallen |
| Sicherheits-Polling der Befehlsqueue | 60 s → 133 DB-Abfragen/s | Annahme; Normalfall ist sofortige Zustellung per NOTIFY |
| Messwerte | 20 Sensoren je Gerät, alle 60 s, ein Batch je Gerät → 2.667 Zeilen/s, 133 Batches/s | Annahme |
| Messwerte pro Tag | 230 Mio. Zeilen | abgeleitet |
| Befehle | Spitze: ein Befehl an alle Geräte (z. B. Patch-Rollout) | Annahme |
| Ausfall | Gateway oder Netz kurz weg, alle verbinden neu | QUALITY_STRATEGY.md |

## 4. Ausführen

Voraussetzungen wie PoC C Ende-zu-Ende (PostgreSQL 16 über `POC_ADMIN_URL`, Go). Rust wird hier nicht gebraucht. In PowerShell im Ordner `poc/f-load`:

```powershell
$env:POC_ADMIN_URL = "postgres://postgres:$($env:POC_PG_PASSWORD)@127.0.0.1:55432/postgres?sslmode=disable"
go test -count=1 -v ./...                     # kleiner Lauf: 300 Agents, ca. 30 s
```

Großer Lauf (10.000 Agents, Referenzintervalle):

```powershell
$env:POC_LOAD_AGENTS = "10000"; $env:POC_LOAD_TENANTS = "50"
$env:POC_LOAD_HEARTBEAT = "30s"; $env:POC_LOAD_POLL = "60s"; $env:POC_LOAD_IDLE = "30s"
go test -timeout 30m -count=1 -v -run TestAgentLoad ./...
```

Weitere Stellgrößen:
- `POC_LOAD_DB_CONNS` (Größe des DB-Pools, Standard 20)
- `POC_LOAD_TM_DEVICES`, `POC_LOAD_TM_ROWS`, `POC_LOAD_TM_WORKERS` (Messwerte)
- `POC_LOAD_REPORT` (Ergebnistabellen zusätzlich in eine Datei schreiben)

Unter Windows wird das Limit für offene Dateien nicht angepasst; sehr große Läufe sind dort nicht geprüft.

## 5. Ergebnisse (2026-11-30)

**Umgebung:**
- Linux-Cloud-Container mit **4 CPU-Kernen und 15 GiB RAM**
- Gateway, Simulator und PostgreSQL 16 laufen auf demselben Host und teilen sich die Kerne
- PostgreSQL in Standardkonfiguration, Go 1.26.0
- Verbindungen über Loopback, also ohne echte Netzlatenz

### Agents

| Messgröße | 1.000 Agents (Stress: HB 1 s, Poll 5 s) | 10.000 Agents (HB 30 s, Poll 60 s) |
| --- | --- | --- |
| Enrollment aller Agents (100 parallel, inkl. Schlüssel, Zertifikat, DB-Eintrag) | 1,7 s | 9,5 s (≈ 1.050/s) |
| Verbindungs-Sturm: alle gleichzeitig, bis alle Sitzungen aktiv | 0,1 s, 0 Fehlversuche | 6,3 s, 0 Fehlversuche |
| Gateway-Speicher pro Sitzung (Heap + Stacks) | 104 KiB | 100 KiB (gesamt ≈ 1 GiB) |
| Goroutinen pro Sitzung (Gateway inkl. gRPC) | 7 | 7 |
| Leerlauf: Heartbeats/s | 999 | 333 |
| Leerlauf: Gateway-CPU | 0,27 Kerne | 0,23 Kerne |
| Leerlauf: DB-Abfragen/s durch Polling | 200 | 164 |
| Befehlsschub: ein Befehl je Gerät, alle Ergebnisse in der DB nach | 0,5 s | 5,2 s (≈ 1.900 Befehle/s) |
| Befehlslatenz Einstellen → Ergebnis (p50 / p95 / p99 / max) | 60 / 76 / 82 / 85 ms | 271 / 330 / 345 / 358 ms |
| Befehle mit mehr als einer Zustellung | 0 | 0 |
| Wiederverbindungs-Sturm nach 2 s Gateway-Ausfall: alle wieder verbunden nach | 9,4 s | 9,5 s |

### Messwerte (`TestTelemetryIngest`, 1.000 Geräte, 20 Mandanten, 8 parallele Schreiber)

| Messgröße | Wert |
| --- | --- |
| `COPY FROM` unter RLS | **nicht möglich** (PostgreSQL: „COPY FROM not supported with row-level security“) |
| Batch 20 Zeilen (eine Meldung, 20 Sensoren): Schreibrate | ≈ 76.000 Zeilen/s (3.800 Batches/s) |
| Batch 100 Zeilen (5 Meldungen gebündelt): Schreibrate | ≈ 190.000 Zeilen/s |
| Platz je Zeile inkl. Index | ≈ 167 Byte |
| Mandantentrennung | Zeile eines fremden Mandanten → RLS-Fehler; fremdes Gerät im eigenen Mandanten → FK-Fehler |

### Einordnung gegen das Referenzprofil

| Bereich | Bedarf (Profil) | Gemessen | Bewertung |
| --- | --- | --- | --- |
| Sitzungen, Heartbeats | 8.000 Sitzungen, 267/s | 10.000 Sitzungen, 333/s bei 0,23 Kernen | passt mit Reserve |
| Gateway-Speicher | ≈ 800 MiB | ≈ 100 KiB je Sitzung | passt, aber größter Speicherposten; optimierbar (siehe 6.3) |
| Polling | 133 Abfragen/s | 164/s bei 10.000 Agents ohne Auffälligkeiten | passt |
| Messwerte schreiben | 2.667 Zeilen/s | ≈ 76.000 Zeilen/s | passt mit großer Reserve |
| **Messwerte speichern** | **230 Mio. Zeilen/Tag** | **≈ 167 Byte/Zeile → ≈ 38 GB/Tag** | **kritisch** (siehe 6.1) |
| Befehlsschub an alle | 10.000 Befehle | 5,2 s, p99 345 ms, 0 Doppelzustellungen | passt |
| Neuverbindung nach Ausfall | 8.000 Agents | 10.000 in 9,5 s ohne Gleichtakt | passt; hängt vom Backoff ab |

## 6. Befunde

1. **Speicherplatz für Messwerte ist der erste Engpass, nicht CPU oder Durchsatz.**
   - Rohwerte im Minutentakt belegen im Referenzprofil etwa 38 GB pro Tag, bei 7 Tagen Aufbewahrung also rund 270 GB.
   - Auf einer kleinen VPS ist das nicht tragbar.
   - Für Phase 1 nötig: kurze Aufbewahrung der Rohwerte (z. B. 24–48 h), verdichtete Aggregate (5 min, 1 h) mit längerer Aufbewahrung, ein kompakteres Zeilenformat (z. B. ein Datensatz je Gerät und Minute mit Wert-Array) und das Löschen ganzer Partitionen statt `DELETE`.
   - Das betrifft R-012 und die offenen Datenmodell-Entscheidungen. **Die Entscheidung liegt beim Projektinhaber.**
2. **`COPY` ist unter RLS gesperrt.** Massenimport geht nur über `INSERT … SELECT unnest(…)`. Das war hier schnell genug: 76.000 Zeilen pro Sekunde, Batches mit 100 Zeilen schreiben 2,5-mal schneller als Batches mit 20. Bündelung im Gateway lohnt sich also. Eine Rolle mit `BYPASSRLS` für den Import wäre ein Verstoß gegen CLAUDE.md Abschnitt 3 und ist **kein** Ausweg.
3. **Gateway-Speicher ≈ 100 KiB pro Sitzung**, vor allem Puffer von HTTP/2 und TLS mit Standardeinstellungen. Bei 10.000 Sitzungen ist das etwa 1 GiB. Kleinere gRPC-Lese- und Schreibpuffer sind möglich, aber nicht gemessen.
4. **Polling im Gleichtakt** (im PoC behoben): Ohne zufälligen Versatz fragen nach einem Wiederverbindungs-Sturm alle Sitzungen gleichzeitig ab. Der Hub versetzt den ersten Abfragezeitpunkt jetzt zufällig.
5. **Enrollment-Tokens** (im PoC behoben): Die Prüfung durchsuchte alle offenen Tokens linear. Bei 10.000 Tokens war das spürbar. Jetzt ist es ein direkter Zugriff über den SHA-256-Wert. Weil ein Angreifer den Hash nicht gezielt annähern kann, entsteht dadurch kein verwertbarer Zeitunterschied.
6. **Messung des DB-Polling:** `pg_stat_database` meldet Transaktionen verzögert und ordnet sie dem falschen Zeitfenster zu. Für belastbare Zahlen zählt der Test Store-Aufrufe direkt.

## 7. Grenzen und offene Fragen

- **Alles auf einem Host mit 4 Kernen:** Simulator, Gateway und Datenbank konkurrieren um dieselbe CPU. Die Werte sind eher Untergrenzen für das Gateway. Sie sind aber **kein** Beleg für eine bestimmte VPS-Größe. Eine Aussage wie „10.000 Geräte unterstützt“ ist damit nicht belegt (R-011 bleibt offen).
- **Kein echtes Netz:** Loopback ohne Latenz, Paketverlust oder Middlebox. Der WebSocket-Transport ist nicht unter Last gemessen.
- **Kurze Laufzeit:** Minuten, nicht Tage. Autovacuum, Partitionswechsel um Mitternacht, Aufbewahrungsjobs und Berichte über große Partitionen sind nicht gemessen.
- **Messwerte nur geschrieben, nicht gelesen.** Dashboards und Berichte über Millionen Zeilen sind ein eigener Test.
- **PostgreSQL in Standardkonfiguration**, ohne Tuning (shared_buffers, WAL, Checkpoints).
- **Remote-Control-Last** (gleichzeitige Sitzungen, Bitrate) gehört zu PoC E.
- **Kein Mutationstest** für die Lasttests. Die Lasttests prüfen aber harte Eigenschaften: keine Doppelzustellung, kein Sitzungsabbruch im Leerlauf, alle Ergebnisse gespeichert, RLS- und FK-Verletzung bei fremden Zeilen.
- **Nicht ausgeführt (`NOT RUN`):** govulncheck, staticcheck, Secret-Scanner, Lauf unter Windows. Ausgeführt: `go vet`, `gofmt`.

## 8. Abhängigkeiten

Keine neuen gegenüber PoC B und C: grpc-go v1.85.0 (Apache-2.0), protobuf-go v1.36.12 (BSD-3-Clause), pgx v5.13.0 (MIT), Goose v3.30.2 (MIT, nur Test-Harness). Alle kostenlos und mit AGPL-3.0-only kompatibel.

## 9. Kapazitätsmessung für die Referenz-VM (Phase-1-Vorarbeit, E-02/E-04)

Ziel: Wie viel CPU, Arbeitsspeicher und Plattenplatz braucht der **Normalbetrieb** mit N Geräten auf der Referenz-VM (4 Kerne, 16 GB RAM, 500 GB SSD), wenn die Messwerte im kompakten Format aus E-02 gespeichert werden?

### Aufbau (`capacity_test.go`, Migration `00005_telemetry_compact.sql`)

- **Kompaktes Format:** eine Zeile je Gerät und Minute mit allen 20 Sensorwerten als Array (`tm.samples_raw`).
  - Dazu verdichtete Werte je 5 Minuten (`tm.samples_5m`) und je Stunde (`tm.samples_1h`), jeweils mit Minimum, Maximum, Mittelwert und Anzahl.
  - Alle drei Tabellen haben `tenant_id`, RLS mit `ENABLE` und `FORCE`, Policies mit `USING` und `WITH CHECK`, einen Composite-FK auf `q.devices` und sind nach Zeit partitioniert.
  - Die Anwendungsrolle darf nur lesen und einfügen. Gelöscht wird durch Entfernen ganzer Partitionen.
- **Normalbetrieb:**
  - Alle N Geräte sind gleichzeitig online. Das ist strenger als die angenommenen 80 %.
  - Heartbeat alle 30 s, Sicherheits-Polling der Befehlsqueue alle 60 s.
  - Jedes Gerät meldet einmal pro Minute. Das Gateway bündelt alle 5 s je Mandant und schreibt im signierten Mandantenkontext (ADR-0022) mit 4 parallelen Schreibern. Das Messfenster dauert 5 Minuten, nach 60 s Anlauf.
- **Verdichtung:** Eine volle Stunde Rohwerte wird für alle Geräte nachgetragen. Danach laufen die 5-Minuten- und die Stundenverdichtung je Mandant. Ein zweiter Lauf prüft die Idempotenz: Er fügt nichts hinzu.
- **CPU-Messung über `/proc`:**
  - Server = Testprozess (Gateway, Messwert-Schreiber) + alle PostgreSQL-Prozesse.
  - Der Simulator wird getrennt gezählt. Er gehört im Betrieb nicht zum Server.
- **PostgreSQL 16:** eigener Cluster mit einer Konfiguration für 16 GB (`shared_buffers` 4 GB, `effective_cache_size` 12 GB, `work_mem` 16 MB, `max_wal_size` 8 GB, `random_page_cost` 1.1, `synchronous_commit` an).
- **Mandantentrennung** (`TestCompactTelemetryIsolation`), für alle drei Tabellen:
  - Eine Zeile eines fremden Mandanten wird per RLS abgelehnt.
  - Ein fremdes Gerät im eigenen Mandanten wird per FK abgelehnt.
  - Mandant A sieht keine Zeilen von Mandant B.
  - `UPDATE` und `DELETE` sind für die Anwendung verboten.

### Ergebnisse (2026-11-30, Cloud-Container mit 4 Kernen und 15 GiB RAM, Kernel 6.18)

| Geräte | Server-CPU gesamt | davon Gateway + Schreiber | davon PostgreSQL | Simulator-CPU | Gateway-RSS | PostgreSQL-PSS | Messwertzeilen/s | Schreiblatenz p95 | Verdichtung 5 min | Verdichtung 1 h |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 2.500 | 0,09 Kerne | 0,06 | 0,03 | 0,04 | 280 MiB | 244 MiB | 42 | 2 ms | 0,3 s | 0,6 s |
| 5.000 | 0,16 Kerne | 0,11 | 0,05 | 0,07 | 544 MiB | 308 MiB | 83 | 3 ms | 0,6 s | 1,4 s |
| 10.000 | 0,28 Kerne | 0,19 | 0,08 | 0,12 | 1.060 MiB | 422 MiB | 167 | 4 ms | 1,0 s | 2,0 s |
| 15.000 | 0,41 Kerne | 0,29 | 0,12 | 0,16 | 1.552 MiB | 646 MiB | 250 | 5 ms | 1,3 s | 3,2 s |
| 19.000 | 0,50 Kerne | 0,35 | 0,15 | 0,19 | 1.948 MiB | 676 MiB | 317 | 5 ms | 1,8 s | 4,0 s |

In allen Läufen gab es 0 Schreibfehler und 0 Sitzungsabbrüche. Die Soll-Rate an Messwertzeilen wurde jeweils erreicht. Die Verdichtung war vollständig (eine Zeile je Gerät) und idempotent.

Platz je Zeile, inklusive Primärschlüssel-Index, gemessen über alle Läufe:
- Rohzeile (20 Werte): **≈ 248 Byte**
- Verdichtungszeile (3 × 20 Werte): **≈ 466 Byte**

### Hochrechnung Plattenplatz nach E-02

Annahmen: 20 Sensoren je Gerät, eine Meldung pro Minute. Für Stundenwerte wird dieselbe Zeilengröße wie für 5-Minuten-Werte angenommen (gleicher Aufbau; nicht separat gemessen).

| Daten | Aufbewahrung | Zeilen bei 10.000 Geräten | Platz bei 10.000 Geräten | Platz bei 19.000 Geräten |
| --- | --- | --- | --- | --- |
| Rohwerte | 48 h | 28,8 Mio. | ≈ 7 GB | ≈ 14 GB |
| 5-Minuten-Werte | 30 Tage | 86,4 Mio. | ≈ 40 GB | ≈ 77 GB |
| Stundenwerte | 13 Monate (≈ 395 Tage) | 94,8 Mio. | ≈ 44 GB | ≈ 84 GB |
| **Summe** | | | **≈ 92 GB** | **≈ 175 GB** |

Zum Vergleich: Das alte Format (eine Zeile je Sensorwert, PoC F) hätte allein ≈ 38 GB Rohwerte **pro Tag** belegt.

Dazu kommen WAL, Indizes für Abfragen, Sicherungen und die übrigen Produktdaten. Sie sind hier nicht enthalten.

Weil ganze Partitionen gelöscht werden, liegt kurz vor dem Löschen bis zu eine Partition mehr auf der Platte. Bei Monatspartitionen für die 5-Minuten-Werte wären das bis zu 30 Tage zusätzlich, also ≈ +40 GB bei 10.000 Geräten. **Empfehlung:** 5-Minuten-Werte in Tages- oder Wochenpartitionen.

### Bewertung

1. **CPU ist im Normalbetrieb kein Engpass.** 10.000 Geräte brauchen ≈ 0,3 von 4 Kernen. Der Bedarf wächst etwa linear, bei 19.000 Geräten sind es 0,5 Kerne.
2. **Arbeitsspeicher:** Das Gateway braucht ≈ 100 KiB je Sitzung, also ≈ 1 GiB bei 10.000 Geräten und ≈ 2 GiB bei 19.000. Zusammen mit PostgreSQL (`shared_buffers` 4 GB) bleibt auf 16 GB deutlich Luft.
3. **Plattenplatz:** Mit E-02 und dem kompakten Format belegen 10.000 Geräte ≈ 92 GB Messwerte. Das passt auf die 500-GB-SSD. Der Engpass aus PoC F (38 GB pro Tag) ist damit behoben.
4. **Verdichtung:** Bei 10.000 Geräten dauert der 5-Minuten-Lauf ≈ 1 s, der Stundenlauf ≈ 2 s. Das ist unkritisch.
5. **Grenze dieser Messung bei ≈ 20.000 Geräten:** Der Container erlaubt höchstens 20.000 offene Dateien je Prozess, und dieses Limit ließ sich ohne Root-Rechte auf dem Host nicht anheben. Ein Lauf mit 20.000 Geräten scheiterte deshalb beim Verbinden; mit 19.000 lief er durch. **Befund für das Produkt:** Gateway (und Reverse Proxy) brauchen ein Limit für offene Dateien deutlich über der Geräteanzahl, z. B. `LimitNOFILE` im systemd-Dienst bzw. `ulimit nofile` im Docker-Compose-File. Das gehört in die Installationsanleitung.

**Das ist kein Kapazitätsnachweis für „10.000 Geräte“ (R-011).** Gemessen ist nur der Normalbetrieb von Gateway, Messwerten und Verdichtung. Nicht enthalten sind:
- Portal und API mit gleichzeitigen Benutzern, SSE, Berichte und Dashboards über große Partitionen
- Fernsteuerung (Bandbreite, Relay)
- Befehls-Schübe und Wiederverbindungs-Stürme (für 10.000 Geräte in PoC F gemessen, hier nicht wiederholt)
- Autovacuum und Partitionswechsel über Tage
- Sicherungen
- echtes Netz mit TLS-Handshakes von außen

Außerdem lief alles in einem Container auf einem Host, nicht auf einer echten VM mit eigener SSD. Simulator und Server teilten sich die 4 Kerne. Die Server-Werte sind deshalb eher zu hoch als zu niedrig.

### Ausführen

```sh
# PostgreSQL 16 mit Referenz-Konfiguration (siehe Werte oben), dann:
export POC_ADMIN_URL="postgres://postgres:<Passwort>@127.0.0.1:<Port>/postgres?sslmode=disable"
POC_CAP_DEVICES=2500,5000,10000 POC_CAP_WINDOW=5m POC_CAP_WARMUP=60s \
  go test -timeout 120m -count=1 -v -run 'TestCapacity|TestCompactTelemetryIsolation' .
```

Für mehr als ≈ 15.000 Geräte vorher das Limit für offene Dateien prüfen (`ulimit -n`) und gegebenenfalls `net.ipv4.ip_local_port_range` erweitern. Simulator und Gateway laufen hier über Loopback mit einer Adresse.

Ausgeführte Prüfungen: `go vet` und `gofmt` ohne Befund; `TestCompactTelemetryIsolation` und `TestTelemetryIngest` grün. `NOT RUN`: govulncheck, staticcheck, Lauf auf einer echten VM (siehe Empfehlung unten).

**Empfehlung:** Einen Bestätigungslauf auf einer echten VM mit 4 Kernen, 16 GB RAM und SSD machen, mit Simulator auf einem zweiten Rechner. Dafür muss Timo entscheiden, ob er eine VM bereitstellt (z. B. Hyper-V) oder ob eine gemietete VM in Frage kommt (Kosten).

### Bestätigungslauf auf einem VPS (Paket in `vps/`)

Timo stellt dafür einen Hostinger-VPS bereit (2026-12-05). Damit auf dem VPS weder Go noch Rust nötig ist, baut der Workflow `poc-j-vps-paket` ein fertiges Paket (Artifact `daemonica-kapazitaet-linux-amd64`):
- `bin/f-load.test` (vorkompilierte Tests) und `bin/loadsim` (Simulator), statisch gebaut für Linux x86_64;
- die Migrationen aus PoC C und PoC J;
- `messung.sh`: installiert bei Bedarf PostgreSQL 16, legt einen eigenen Cluster nur auf `127.0.0.1:55432` mit zufälligem Passwort an (Konfiguration wie oben, bei weniger als 16 GB RAM anteilig), hebt nur für den Testprozess das Limit für offene Dateien an und schreibt Ergebnisse und Systemdaten nach `results-<Datum>/`;
- `ANLEITUNG.md`: Schritt-für-Schritt-Anleitung für Windows-PC und SSH.
- `--pg-version 18` nimmt das PostgreSQL aus Ubuntu 26.04 statt PostgreSQL 16 aus apt.postgresql.org. Geprüft 2026-12-06 in einem Ubuntu-26.04-Container (PostgreSQL 18.6, 500 Geräte, beide Tests grün). Der Weg über apt.postgresql.org unter 26.04 ist dort `NOT RUN` (Paketarchiv aus der Testumgebung nicht erreichbar).

Der Workflow führt das Skript vor dem Hochladen einmal kurz auf dem Runner aus (500 und 2.000 Geräte, 1 Minute). Der Test nutzt `POC_LOADSIM_BIN`, wenn der Simulator vorgebaut ist; sonst baut er ihn wie bisher mit `go build`.

Grenze: Simulator und Server laufen weiter auf **derselben** Maschine über Loopback. Der Simulator wird getrennt gemessen, belegt aber Kerne und Speicher mit.


### Ergebnisse auf dem VPS (2026-12-06)

**Umgebung:** Hostinger KVM 2, nur für den Test genutzt
- **2 Kerne** (AMD EPYC 9354P), **8 GB RAM** (7,7 GiB nutzbar), 100 GB SSD, kein Swap
- Ubuntu 26.04.1 LTS, Kernel 7.0, PostgreSQL 16.16 aus apt.postgresql.org
- Konfiguration anteilig: `shared_buffers` 1,9 GB, `effective_cache_size` 5,8 GB (sonst wie oben)
- Limit offene Dateien für den Testprozess: 1.048.576
- Simulator auf derselben Maschine (Loopback), Messfenster 5 Minuten je Größe, 60 s Anlauf

| Geräte | Server-CPU gesamt | davon Gateway + Schreiber | davon PostgreSQL | Simulator-CPU | Gateway-RSS | PostgreSQL-PSS | Messwertzeilen/s | Schreiblatenz p95 | Verdichtung 5 min | Verdichtung 1 h |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 2.500 | 0,10 Kerne | 0,07 | 0,04 | 0,04 | 279 MiB | 145 MiB | 42 | 6 ms | 0,3 s | 0,6 s |
| 5.000 | 0,19 Kerne | 0,13 | 0,06 | 0,07 | 533 MiB | 210 MiB | 83 | 7 ms | 0,6 s | 1,1 s |
| 10.000 | 0,34 Kerne | 0,23 | 0,11 | 0,11 | 1.003 MiB | 326 MiB | 167 | 10 ms | 1,0 s | 2,2 s |
| 20.000 | 0,59 Kerne | 0,41 | 0,18 | 0,17 | 1.985 MiB | 558 MiB | 333 | 15 ms | 2,4 s | 4,4 s |

- In allen Läufen: 0 Schreibfehler, 0 Sitzungsabbrüche, Soll-Rate erreicht, Verdichtung vollständig. `TestCapacity` und `TestCompactTelemetryIsolation` grün.
- Die Fehler im PostgreSQL-Protokoll (RLS-, FK- und Rechteverletzungen) stammen aus den Negativtests von `TestCompactTelemetryIsolation` und sind erwartet.
- Platz je Zeile bestätigt: Rohzeile ≈ 245 Byte, Verdichtungszeile ≈ 465 Byte.
- **20.000 Geräte liefen durch.** Im Container scheiterte diese Größe am Limit von 20.000 offenen Dateien. Das bestätigt den Befund: Mit `LimitNOFILE` deutlich über der Geräteanzahl ist 20.000 kein Problem.
- **Steal-Zeit:** Während des Laufs (≈ 30 min) gingen ≈ 260 CPU-Sekunden an andere VMs des Hosts, also ≈ 7 % der Rechenzeit. Auf geteilten VPS ist das normal. Die gemessenen CPU-Werte sind trotzdem gültig, weil sie die tatsächlich genutzte Rechenzeit zählen.

**Vergleich mit dem Container (4 Kerne):** Bei 10.000 Geräten 0,34 statt 0,28 Kerne und 1.003 statt 1.060 MiB Gateway. Die Werte passen also auf beiden Maschinen zusammen, und der Bedarf wächst linear mit der Gerätezahl. Gemessen pro 1.000 Geräte:
- CPU ≈ 0,03 Kerne
- Gateway-Speicher ≈ 100 MiB
- PostgreSQL-Speicher ≈ 25 MiB plus Grundbedarf ≈ 90 MiB (ohne `shared_buffers`, die PostgreSQL bei Bedarf füllt)
- Plattenplatz für Messwerte nach E-02 ≈ 9,2 GB (Hochrechnung oben)

### Größenempfehlung (Vorschlag, noch nicht beschlossen)

Gemessen ist nur der **Normalbetrieb** (siehe Grenzen oben). Die Empfehlung plant deshalb großzügige Reserven ein:
- CPU: Normalbetrieb höchstens ≈ 25 % der Kerne. Der Rest bleibt für Wiederverbindungs-Stürme, Befehlsschübe, Portal, Berichte, Sicherungen und Fernsteuerungs-Relay.
- RAM: Gateway + PostgreSQL + 25 % `shared_buffers` + mindestens 2 GB für Betriebssystem, Portal und Puffer.
- Platte: Messwerte × 1,5 (WAL, Indizes für Abfragen, eine zusätzliche Partition vor dem Löschen) + 20 GB für System und übrige Daten. Sicherungen gehören auf ein anderes Ziel.

| Geräte (bis) | Kerne | RAM | SSD | Begründung |
| --- | --- | --- | --- | --- |
| 2.500 | 2 | 4 GB | 60 GB | CPU ≈ 0,1 Kerne, RAM ≈ 0,5 GB, Messwerte ≈ 23 GB |
| 5.000 | 2 | 8 GB | 100 GB | CPU ≈ 0,2 Kerne, RAM ≈ 0,8 GB, Messwerte ≈ 46 GB. **Entspricht dem getesteten VPS.** |
| 10.000 | 4 | 16 GB | 200 GB | CPU ≈ 0,35 Kerne, RAM ≈ 1,4 GB, Messwerte ≈ 92 GB. **Referenz-VM.** |
| 20.000 | 8 | 32 GB | 400 GB | CPU ≈ 0,6 Kerne, RAM ≈ 2,6 GB, Messwerte ≈ 175 GB |

Einordnung:
- **Platte ist der begrenzende Faktor, nicht CPU oder RAM.** Der getestete VPS mit 2 Kernen und 8 GB hat 20.000 Geräte im Normalbetrieb verkraftet (0,6 Kerne, ≈ 2,5 GB Server-RAM). Seine 100-GB-Platte reicht nach E-02 aber nur für etwa 5.000 Geräte mit Reserve.
- Die Kern- und RAM-Werte für 10.000 und 20.000 sind bewusst großzügig, weil Lastspitzen und Portal hier nicht gemessen sind. Wer Platte separat erweitern kann, kommt eventuell mit weniger Kernen aus. Das sollte erst nach einem Lauf mit `--mit-lastspitzen` (Befehlsschub und Wiederverbindungs-Sturm) und einem Portal-Lasttest entschieden werden.
- Bei kürzerer oder längerer Aufbewahrung als in E-02 ändert sich die Plattenspalte entsprechend.

**Das ist weiterhin kein Kapazitätsnachweis im Sinne von R-011.** Es ist eine belegte Grundlage für eine Größenempfehlung im Normalbetrieb. Die Empfehlung ist ein Vorschlag; die Entscheidung liegt bei Timo.

`NOT RUN` auf dem VPS: `--mit-lastspitzen`, Portal/API-Last, Fernsteuerung, Autovacuum und Partitionswechsel über Tage, Sicherung.
