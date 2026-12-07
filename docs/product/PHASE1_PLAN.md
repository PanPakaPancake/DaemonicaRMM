# Phase-1-Plan – Core und Sicherheitsfundament

**Stand:** 2026-12-06 (Reihenfolge von Timo bestätigt; Entscheidungen D-01 bis D-08 getroffen)
**Für:** Timo
**Bezug:** `docs/product/ROADMAP.md` (Phase 1), `docs/adr/PHASE0_DECISIONS.md`, `docs/adr/PHASE1_DECISIONS.md`, ADR-0022, `docs/security/SECURITY_GATES.md`, `docs/security/RISK_REGISTER.md`

Dieser Plan legt fest, **in welcher Reihenfolge** wir das Fundament bauen, woran wir erkennen, dass ein Meilenstein fertig ist, und **was du vorher entscheiden musst**. Er enthält keine Kalenderdaten (siehe ROADMAP, „Keine Kalenderdaten“). Fortschritt wird an bestandenen Prüfungen gemessen.

## 1. Ausgangslage

Phase 0 ist abgeschlossen. Alle Prototypen (PoC A–J) liegen unter `poc/`. Daraus übernehmen wir **Erkenntnisse und getestete Muster**, aber keinen Code ungeprüft. Produktcode entsteht neu, mit Tests und Security Gates.

Bereits entschieden und in diesem Plan vorausgesetzt:

| Thema | Entscheidung | Quelle |
| --- | --- | --- |
| Mandantentrennung in der DB | signierter, verbindungsgebundener Tenant-Kontext; Auflagen in Phase 1 | ADR-0022, E-01 |
| Reverse Proxy | Proxy reicht Agent-TLS nur durch; Gateway prüft Gerätezertifikate selbst | E-03 |
| Ports | alles über 443 mit SNI-Weiterleitung | E-09, PoC I |
| Messwerte | roh 48 h, 5 min 30 Tage, 1 h 13 Monate, kompaktes Format | E-02 |
| Referenz-VM | 4 Kerne, 16 GB RAM, 500 GB SSD; Größentabelle aus VPS-Messung (PoC J) | E-04, `poc/f-load/README.md` §9 |
| WebRTC im Agent | webrtc-rs, libwebrtc als Rückfall | E-07 |
| WASM / native Plugins | wasmtime (Agent), wazero (Server); native Plugins in 1.0 mit Sandbox nach ADR-0023 | E-10, E-11, ADR-0023 |
| Geräte ohne TPM | erlaubt, sichtbar markiert; Mandant kann TPM verlangen | R-027 |
| UAC/Anmeldebildschirm | nicht in 1.0 | R-028 |

**Hinweis:** Die WebRTC-Bibliothek (O-004/E-07), die WASM-Runtime (O-006/E-11) und die native Sandbox (O-007/ADR-0023) sind schon entschieden. Sie betreffen erst Phase 5 bzw. 8 und sind hier keine offenen Fragen mehr.

## 2. Was Phase 1 liefert

Am Ende von Phase 1 gibt es noch **keine RMM-Funktionen** (kein Monitoring, keine Fernsteuerung). Es gibt ein installierbares Grundsystem, auf dem alles Weitere sicher aufsetzt:

- Server (Go) und Weboberfläche (React) als Grundgerüst
- Datenbank mit Mandantentrennung nach ADR-0022, Migrationen, Rollen
- Anmeldung mit MFA, Rollen und Rechte, Service Accounts, API-Tokens
- Audit-Log, Outbox und interne Jobs
- interne PKI, Geräteanmeldung (Enrollment) und Gerätezertifikate, ein Test-Agent in Rust, der sich anmeldet und Heartbeats schickt
- Installation per Docker Compose auf einer frischen Ubuntu-VM, alles über Port 443
- CI mit Tests und Sicherheitsprüfungen für jeden PR

**Phase-1-Gate (aus der ROADMAP):** Cross-Tenant-Negativtests, Auth- und Sessiontests, Migrationstests und eine sichere Grundinstallation sind erfolgreich.

## 3. Reihenfolge der Bausteine

Jeder Meilenstein besteht aus mehreren kleinen PRs. Ein Meilenstein ist erst fertig, wenn sein Prüfkriterium erfüllt ist. Die Reihenfolge folgt den Abhängigkeiten: Was andere Bausteine braucht, kommt zuerst.

```
M1 Grundgerüst + CI
 └─ M2 Datenbankfundament (ADR-0022-Auflagen)
     └─ M3 API-Vertrag (OpenAPI)
         ├─ M4 Audit, Outbox, interne Jobs
         │   └─ M5 Identity & Access (Login, MFA, Rollen, Tokens)
         │       └─ M6 Weboberfläche Grundgerüst
         └─ M7 PKI, Enrollment, Agent-Gateway, Test-Agent   (braucht M4 + M5)
             └─ M8 Installation, Betrieb, Phase-1-Gate
```

### M1 – Grundgerüst und CI

**Stand 2026-12-06:** umgesetzt im ersten M1-PR; CI-Nachweis in `docs/quality/CI_PIPELINE.md`.

**Inhalt**
- Ordnerstruktur im Repo: `server/` (Go), `web/` (React/Vite), `agent/` (Rust), `proto/` (Protobuf), `api/` (OpenAPI), `deploy/` (Compose). Die PoCs bleiben unter `poc/` und werden nicht verändert.
- Go-Server mit `net/http` + Chi v5, Konfiguration, strukturiertes Logging ohne Geheimnisse, Health-Endpunkt.
- React + TypeScript + Vite, Tailwind v4, shadcn/ui (Base UI), TanStack Router/Query, keine externen Fonts oder CDNs.
- Rust-Workspace für Agent-Bausteine (zunächst nur Gemeinsames und Test-Agent).
- GitHub Actions für jeden PR: Build, Tests, Linter, Formatter, Abhängigkeits- und Lizenzprüfung, Secret-Scan, SAST. Werkzeuge siehe D-04.
- Lizenz-Erlaubnisliste (AGPL-kompatibel) als Datei im Repo; CI bricht bei unbekannter Lizenz ab.

**Prüfkriterium:** Ein leerer PR läuft komplett grün durch; ein absichtlich eingebautes Testgeheimnis und eine unerlaubte Lizenz werden von der CI erkannt (Negativtest der Gates).

### M2 – Datenbankfundament

**Stand 2026-12-06:** umgesetzt im M2-PR; Details in `docs/architecture/TENANT_CONTEXT.md`.

**Inhalt**
- Goose-Migrationen (SQL-first), Start der Migration nur als eigener Befehl, nie automatisch beim App-Start.
- Datenbankrollen: Eigentümer (Migrationen), Laufzeitrolle (kein Superuser, kein `BYPASSRLS`), Leserolle für Berichte später.
- Tenant-Kontext nach ADR-0022 als Produktcode, inklusive aller **Auflagen**:
  - Schlüsselrotation (alter und neuer Schlüssel gleichzeitig gültig, danach alter gesperrt),
  - Systemjobs ohne Mandantenbezug über eng begrenzte `SECURITY DEFINER`-Funktionen statt `BYPASSRLS`,
  - Verhalten mit partitionierten Tabellen,
  - zeitkonstanter Signaturvergleich (im Security Review geprüft),
  - Zusammenspiel mit sqlc + pgx.
- **Automatische Schutzprüfung:** Ein Test durchsucht nach jeder Migration alle Tabellen. Jede Tabelle mit `tenant_id` muss RLS mit `ENABLE` und `FORCE`, Policies mit `USING` und `WITH CHECK`, passende Grants und Composite-FKs haben. Sonst schlägt die CI fehl.
- Gemeinsames Test-Werkzeug für Cross-Tenant-Negativtests (SELECT, INSERT, UPDATE, DELETE, JOIN, FK), das jede spätere Tabelle nutzt.

**Prüfkriterium:** Alle Auflagen von ADR-0022 mit Tests erledigt; ADR-0022 Review-Datum eingetragen; Migrationstest (leere DB → aktuelle Version, und Upgrade von der Vorversion) grün.

### M3 – API-Vertrag

**Stand 2026-12-06:** umgesetzt im M3-PR; Regeln in `docs/architecture/API_CONVENTIONS.md`.

**Inhalt**
- OpenAPI-Datei unter `api/` als einzige Quelle für REST-Typen; Version und Generatoren gepinnt (siehe D-03).
- Gemeinsames Fehlerformat (Problem Details, RFC 9457), Seitenaufteilung, Idempotency-Key für schreibende Aufrufe, API-Versionierung.
- Generierte Go-Server-Schnittstellen und TypeScript-Client; CI prüft, dass die generierten Dateien aktuell sind.
- Protobuf-Verträge für den Agent unter `proto/`, mit `buf lint` und Prüfung auf inkompatible Änderungen.

**Prüfkriterium:** Contract-Tests gegen den Vertrag laufen in CI; eine absichtlich inkompatible Vertragsänderung wird erkannt.

### M4 – Audit, Outbox und interne Jobs

**Stand 2026-12-06:** umgesetzt im M4-PR; Details in `docs/architecture/AUDIT_JOBS_OUTBOX.md`. Die Speicherung von `Idempotency-Key` für die API kommt mit den ersten fachlichen Schreib-Endpunkten (M5 Teil 3). Audit-Einträge ohne Kundenbezug gehen seit M5 Teil 1 in die Kette des MSP-Mandanten (ADR-0024), eine eigene globale Kette ist damit nicht nötig.

**Inhalt**
- Audit-Log: nur anhängen, nie ändern; wer, was, wann, Mandant, Ergebnis; manipulationserkennbar (Hash-Kette); keine Geheimnisse.
- Outbox für Domain Events, idempotent verarbeitet.
- Interne Jobs mit Leases, Fencing, Retry und Dead Letter (Muster aus PoC C), getrennt von der späteren Agent-Befehlsqueue.
- Wartungsjobs (abgelaufene Leases, alte Partitionen) als interne, zeitgesteuerte Jobs; kein externer Cron.

**Prüfkriterium:** Tests für doppelte Zustellung, Absturz mitten im Job, Lease-Ablauf und Mandantentrennung der Audit-Einträge.

### M5 – Identity & Access

**Stand 2026-12-07:** D-09 bis D-14 entschieden; Umsetzung in vier Teil-PRs, Technik in ADR-0024 (Accepted 2026-12-07).

| Teil | Inhalt | Stand |
| --- | --- | --- |
| 1 | Benutzer, Passwörter, Anmeldung, Sitzungen, CSRF-Schutz, Kontosperre und IP-Grenze, Ersteinrichtung mit Code; MSP als Mandant und Heimat der globalen Audit-Einträge | umgesetzt (PR 29, gemergt 2026-12-07) |
| 2a | MFA: TOTP, Wiederherstellungscodes, erneute MFA (Step-up) vor Änderungen an den Faktoren, Schlüsseldatei für verschlüsselte Geheimnisse | umgesetzt (PR offen) |
| 2b | MFA: Passkeys (WebAuthn, `go-webauthn`) als zweiter Faktor | offen |
| 3 | Rollen und Rechte (D-10, D-11), Kunden- und Benutzerverwaltung, Admin-Reset (D-14), Notfallweg per Kommandozeile, `Idempotency-Key`-Speicher für die ersten fachlichen Schreib-Endpunkte | offen |
| 4 | Persönliche API-Tokens, Service Accounts (Client Credentials), RateLimit-Header im Vertrag, Lint-Regel `owasp-rate-limit` zurück auf „error“ | offen |

**Inhalt** (Details hängen von D-01 und D-02 ab)
- Benutzer, Passwort-Hashing mit Argon2id, Sperre und Verzögerung bei Fehlversuchen, Rate Limiting.
- MFA (Verfahren siehe D-01), Wiederherstellungscodes, MFA-Pflicht für privilegierte Konten.
- Browser-Sitzungen über sichere Cookies (`HttpOnly`, `Secure`, `SameSite`), CSRF-Schutz, Sitzungsliste und Abmelden aller Sitzungen.
- RBAC: MSP-Rollen, Techniker, Kundenrollen; Rechte immer pro Mandant und Objekt geprüft; Tenant-Kontext nur aus der Anmeldung abgeleitet, nie aus Browser-Eingaben.
- Service Accounts mit OAuth 2.0 Client Credentials (`private_key_jwt` bevorzugt), kurzlebige opaque Access Tokens.
- Persönliche API-Tokens: an den Benutzer gebunden, mit Scopes, Ablauf und Widerruf.
- Erste Einrichtung: sicherer Weg zum ersten Administrator (siehe D-06).

**Offener Punkt aus M3:** Die Lint-Regel `owasp-rate-limit` in `api/vacuum-ruleset.yaml` steht bis M5 auf „warn“. Mit dem Rate Limiting in M5 kommen die RateLimit-Header in den Vertrag; danach wird die Regel wieder auf „error“ gesetzt. M5 ist erst damit abgeschlossen.

**Prüfkriterium:** Auth- und Sessiontests (Login, MFA, Sperre, Ablauf, Widerruf, CSRF, IDOR/BOLA, Rechteausweitung), ASVS-5.0-Abschnitte für Authentifizierung, Sitzungen und Autorisierung in `docs/security/ASVS_MAPPING.md` mit Testnachweis.

### M6 – Weboberfläche Grundgerüst

**Inhalt**
- Anmeldung, MFA-Einrichtung, Profil, Sitzungen.
- Benutzer- und Rollenverwaltung, Mandantenwechsel (nur erlaubte Mandanten), Audit-Ansicht.
- Designsystem nach `docs/design/DESIGN_GUIDE.md`: Dark Theme, Tastaturbedienung, Reduced Motion, Kontrast nach WCAG 2.2 AA, Deutsch und Englisch.

**Prüfkriterium:** Browser-Tests der Abläufe, automatischer Barrierefreiheits-Check, keine externen Ressourcen (CSP-Test).

### M7 – PKI, Enrollment und Agent-Gateway

**Inhalt**
- Interne CA mit Root und Intermediate (Ablage des Root-Schlüssels siehe D-05).
- Enrollment-Tokens (einmalig, kurzlebig, an Mandant gebunden), Gerätezertifikate 90 Tage, Erneuerung um Tag 60, sofortiger serverseitiger Widerruf.
- Agent-Gateway mit gRPC über HTTP/2 und WebSocket-Fallback auf einem gemeinsamen Nachrichtenmodell (Muster aus PoC B), mTLS im Gateway selbst (E-03).
- Hello, Heartbeat, Messung der Uhrabweichung (R-025), Limit für offene Dateien über der Geräteanzahl (Befund PoC J).
- Test-Agent in Rust (Kommandozeile), der sich anmeldet, Zertifikate erneuert und Heartbeats schickt. Der echte Windows-Agent mit TPM, Dienst und GUI folgt in Phase 2.

**Prüfkriterium:** Enrollment mit gültigem, abgelaufenem, wiederverwendetem und fremdem Token; widerrufenes Gerät wird sofort getrennt; Contract-Tests über beide Transporte; Gerät von Mandant A erreicht nie Daten von Mandant B.

### M8 – Installation, Betrieb und Phase-1-Gate

**Inhalt**
- Docker-Compose-Vorlage mit allem über Port 443 und SNI-Weiterleitung (E-03, E-09), lokale Volumes, Ressourcenlimits nach Größentabelle.
- Installationsanleitung für eine frische Ubuntu-LTS-VM, die du selbst nachvollziehen kannst.
- Hinweise zu Sicherung und Wiederherstellung (VM-/Host-Backup, PostgreSQL-Dump), erster Restore-Test.
- Abschluss-Review nach Security Gate 5, Threat Model und Risikoregister aktualisiert.

**Prüfkriterium = Phase-1-Gate:** Du installierst das System auf einer frischen VM nach Anleitung, meldest dich mit MFA an, legst zwei Mandanten an und meldest den Test-Agent an. Alle Negativtests der Phase sind grün.

## 4. Was in Phase 1 bewusst noch nicht kommt

- Windows-Agent mit Dienst, TPM und Tauri-GUI (Phase 2; R-026 und die TPM-Markierung aus R-027 werden dort umgesetzt).
- Monitoring, Messwerte, Befehlsqueue für Geräte (Phase 3).
- Fernsteuerung (Phase 5), Plugins (Phase 8).
- Lastspitzen-Lauf aus PoC J: sinnvoll erst mit dem echten Datenmodell in Phase 3.

## 5. Wie du beteiligt bist

- **Entscheidungen** in `docs/adr/PHASE1_DECISIONS.md` (D-01 bis D-08), am 2026-12-06 getroffen.
- **Freigaben:** Nach jedem Meilenstein bekommst du eine kurze Zusammenfassung, was fertig ist, was getestet wurde und was offen bleibt.
- **Ausprobieren:** Ab M6 gibt es fertige Container-Images aus der CI, sodass du nichts selbst bauen musst. Ab M8 installierst du auf einer frischen VM.

## 6. Risiken in Phase 1

| Risiko | Warum es in Phase 1 zählt | Maßnahme in diesem Plan |
| --- | --- | --- |
| R-001 Cross-Tenant-Zugriff | Fundament für alle späteren Daten | M2: automatische Schutzprüfung jeder Tabelle, gemeinsames Negativtest-Werkzeug |
| R-006 Token-Missbrauch | Tokens entstehen in M5 | kurzlebige opaque Tokens, Scopes, Widerruf, Audit; Laufzeiten nach D-02 |
| R-007 Kompromittierte PKI | CA entsteht in M7 | Root/Intermediate getrennt, Root-Ablage nach D-05 |
| R-018 Abhängigkeit wird kostenpflichtig | in Phase 1 kommen die meisten Abhängigkeiten dazu | Lizenz- und Kostenprüfung in der CI und vor jeder neuen Abhängigkeit |
| R-021 Proxy verliert Geräteidentität | Compose-Vorlage entsteht in M8 | Deployment-Test: Gateway sieht das Gerätezertifikat, Header werden ignoriert |
| R-011 Kapazität | Größentabelle aus PoC J ist Simulation | keine Kapazitätszusage; Nachmessung mit echtem Datenmodell in Phase 3 |
| R-030 (neu) Review-Kapazität | sicherheitskritischer Produktcode ohne zweites fachkundiges Augenpaar | siehe Risikoregister; Merge-Regel nach D-07 |

## 7. Nicht geprüft / offen

- Die Reihenfolge ändert sich nicht ohne deine Zustimmung.
- Werkzeugversionen (Go, Node, Rust, Generatoren) werden in M1 bzw. M3 nach aktueller Lizenz- und Kostenprüfung gepinnt; hier ist noch keine Version festgelegt.
- OpenAPI 3.2: Unterstützung durch die Generatoren ist zum Zeitpunkt dieses Plans nicht geprüft (siehe D-03).
