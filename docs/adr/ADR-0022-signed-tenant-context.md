# ADR-0022: Signierter, verbindungsgebundener Tenant-Kontext für PostgreSQL RLS

- Status: Accepted (freigegeben von Timo am 2026-11-30, mit Auflagen siehe unten)
- Datum: 2026-11-30
- Entscheider: Projektverantwortlicher
- Bezug: ADR-0006, O-001, R-001, PoC A (`poc/a-tenant-context/`)

## Kontext

ADR-0006 legt Shared Schema mit `tenant_id` und RLS fest und verlangt vor der Implementierung einen manipulationsresistenten Tenant-Kontext. Eine frei setzbare PostgreSQL-Sessionvariable darf nicht der alleinige Sicherheitsanker sein. PoC A hat nachgewiesen, dass genau diese naive Variante durch eine SQL-Injection (`set_config`) ausgehebelt wird.

## Entscheidung

1. Das Backend leitet die erlaubte Mandantenliste ausschließlich aus der authentifizierten Identität ab.
2. Pro Transaktion setzt es transaktionslokal `daemonica.ctx = v1.<key_id>.<payload>.<hmac>`. Payload: Mandantenliste, PID der DB-Verbindung, Ablaufzeit (Standard 60 s). Signatur: HMAC-SHA256.
3. Alle RLS-Policies verwenden `tenant_id = ANY ((SELECT ctx.allowed_tenants())::uuid[])` in `USING` und `WITH CHECK`.
4. `ctx.allowed_tenants()` ist eine `SECURITY DEFINER`-Funktion der Rolle `daemonica_ctx` mit festem `search_path`. Sie prüft Format, Schlüssel, Signatur, PID und Ablauf und bricht bei jedem Fehler mit `insufficient_privilege` ab. Ohne Kontext liefert sie eine leere Liste (keine Zeilen).
5. Der HMAC-Schlüssel liegt in `ctx.hmac_keys`, nur für `daemonica_ctx` lesbar, und in der Backend-Konfiguration (nicht in Git, nicht im Image).
6. Rollenmodell: `daemonica_owner` und `daemonica_ctx` ohne Login; `daemonica_migrator` für Migrationen; `daemonica_app` als Laufzeitrolle nur mit DML-Rechten, ohne Mitgliedschaften, ohne Superuser/BYPASSRLS/CREATE/TEMP.
7. Alle mandantengebundenen Tabellen: `ENABLE` + `FORCE ROW LEVEL SECURITY`, Composite Keys mit `tenant_id`.

## Alternativen

| Alternative | Bewertung |
| --- | --- |
| Naive Sessionvariable | Im PoC durch SQL-Injection umgangen. Verworfen. |
| Signierter Kontext ohne Verbindungsbindung | Mitgeschnittene Kontexte wären auf anderen Verbindungen wiederverwendbar. Schwächer. |
| Setter-Funktion schreibt Kontext in Temp-Tabelle | Erfordert TEMP-Recht für die Laufzeitrolle; kein Sicherheitsgewinn gegenüber dem Vorschlag. Nur auf Papier bewertet. |
| Eine DB-Rolle pro Mandant + `SET ROLE` | `SET ROLE` ist ebenso per SQL-Injection ausführbar, wenn die Laufzeitrolle Mitglied ist; viele Rollen erschweren Betrieb. Verworfen. |
| Eigene Datenbank pro Mandant | Widerspricht ADR-0006. Nicht betrachtet. |

## Konsequenzen

- Jeder DB-Zugriff mit Mandantenbezug läuft über einen zentralen Transaktions-Helper; direkter Pool-Zugriff ohne Kontext liefert keine Daten.
- Etwa 0,2 ms zusätzlicher Aufwand pro Transaktion (PoC-Messung, Größenordnung).
- Kein Transaktions-Pooler (PgBouncer Transaction-Mode) zwischen Backend und PostgreSQL, solange die PID-Bindung gilt.
- Schlüsselrotation und mandantenübergreifende Systemjobs brauchen eigene Verfahren (siehe offene Punkte).

## Sicherheit / Datenschutz / Kosten

- Schützt gegen SQL-Injection in der Laufzeitrolle, nicht gegen Codeausführung im Backend oder einen kompromittierten DB-Superuser.
- Nur PostgreSQL-Bordmittel (pgcrypto) und Go-Standardbibliothek; keine Kosten, keine neuen Laufzeitabhängigkeiten.
- **Auflagen der Freigabe (Phase 1, vor der ersten mandantengebundenen Fachtabelle, jeweils mit Tests):** Schlüsselrotation; Konzept für Systemjobs ohne Mandantenbezug (Ansatz aus PoC C: eng begrenzte `SECURITY DEFINER`-Funktionen statt `BYPASSRLS`); Verhalten mit partitionierten Tabellen; zeitkonstanter Signaturvergleich im Security Review; sqlc-Integration.

## Stand der Auflagen

- 2026-12-06 (Phase 1 / M2, umgesetzt im Produktcode unter `server/internal/db/`, Details in `docs/architecture/TENANT_CONTEXT.md`):
  - Schlüsselrotation: mehrere gleichzeitig gültige Schlüssel, `db ctx-key add/retire`, Test `TestKeyRotation`.
  - Systemjobs: `SECURITY DEFINER`-Funktionen der Rolle `daemonica_system` mit eigener, enger Policy statt `BYPASSRLS`, Test `TestSystemJobPattern`.
  - Partitionierte Tabellen: RLS auf Eltern- und jeder Partition, keine App-Rechte auf Partitionen, Tests in `TestCrossTenantOnFixture`.
  - Zeitkonstanter Signaturvergleich: XOR über alle 32 Byte nach strenger Formatprüfung; Bewertung im Security Review steht aus.
  - sqlc-Integration: `server/sqlc.yaml`, generierter Code in `internal/db/coredb`, CI-Prüfung mit `sqlc diff`.
- Die Entscheidung selbst ist unverändert. Das Review nach Erledigung der Auflagen steht aus (Timo).

## Tests / Evidence / Review-Datum

- Evidence: `poc/a-tenant-context/README.md`, Testlauf 2026-11-30, 13 Tests PASS, Mutationstest bestanden.
- `NOT RUN`: PostgreSQL 17 via Docker Compose, govulncheck, staticcheck, Secret-Scan.
- Freigabe: Timo, 2026-11-30 (Entscheidung E-01 im Entscheidungsüberblick nach Phase 0).
- Review-Datum: nach Erledigung der Auflagen, spätestens vor dem ersten Release.
