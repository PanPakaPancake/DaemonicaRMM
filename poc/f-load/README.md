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
