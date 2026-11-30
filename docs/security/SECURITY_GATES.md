# Security Gates – verpflichtende Entwicklungsprüfungen

## Grundsatz

Security Reviews sind feste Entwicklungsschritte, nicht nur ein Releaseabschluss. Ein Prüfbericht muss Code-Commit, Umfang, Tools/Versionen, Ergebnisse, Findings und offene Punkte enthalten. Nicht ausgeführte Prüfungen heißen `NOT RUN` und gelten nicht als bestanden.

## Gate 0 – Architekturgrundlage

- System- und Datenflussdiagramme
- Trust Boundaries
- Asset-Inventar
- STRIDE
- Attack Trees für kritische Funktionen
- initiales Risk Register
- Sicherheitsanforderungen und Testplan

**Freigabe:** Architekturverantwortlicher / Projektverantwortlicher.

## Gate 1 – Feature Security Assessment

Vor Implementierung: betroffene Module, Daten, Rechte, Tenant, externe Verbindungen, Missbrauchs- und Fehlerfälle identifizieren; Tests spezifizieren.

## Gate 2 – Security Design Review

Vor Coding: AuthN/AuthZ, Input/Output, Secrets, Kryptografie, Datenfluss, Audit, Egress, Fehlerverhalten und ASVS-Mapping prüfen.

## Gate 3 – Implementierungsbegleitend

- SAST / Linter / Formatter
- Dependency, License und Secret Scanning
- Unit- und negative Tests
- Review privilegierter Pfade
- Threat Model bei neuen Risiken aktualisieren

## Gate 4 – Pull Request

- relevante Tests und Contract Tests
- Cross-Tenant-Tests
- AuthZ und Scope Tests
- Security Scans
- API/Schema-Kompatibilität
- Code Review und dokumentierte Findings

Pflichtprüfungen blockieren Merge. Keine Abschwächung oder Entfernung der Prüfungen ohne dokumentierten, menschlich genehmigten Ausnahmeprozess.

## Gate 5 – Modul-/Meilensteinreview

- modulübergreifende Angriffsflächen
- RLS und Datenbeziehungen
- Datenfluss und externe Provider
- Integration und DAST, wo sinnvoll
- Threat Model und Risk Register aktualisieren

## Gate 6 – Release Review

- Release Security Report
- ASVS Mapping Stand
- SAST/DAST/Dependency/License/Container/Secret Ergebnisse
- SBOM und Build Provenance
- Signaturprüfung
- Datenbankmigration und Upgrade Tests
- Deployment-/Restore-Test
- offene Risiken mit menschlicher Entscheidung

## Blocker-Regeln

- Critical und High Findings blockieren Release.
- Sicherheitskontrollen wie Tenant Isolation, AuthZ oder Signaturprüfung dürfen nicht durch Risikoakzeptanz umgangen werden.
- Sonstige Restrisiken benötigen explizite menschliche Freigabe, begründete Kompensationsmaßnahme und Review-Datum.
- Claude darf kein Risiko selbst akzeptieren.
- Externer Penetrationstest ist für 1.0 nicht verpflichtend beschlossen.

## Dokumentationsvorlage

Jeder Bericht enthält:
- Review-ID und Datum
- Commit / Branch / PR / Build ID
- Umfang und geänderte Module
- zugeordnete Threats/ASVS Controls
- Prüfschritte, Tools und genaue Versionen
- Testergebnisse / Evidence Links
- Findings inkl. Severity und Reproduktionshinweis
- Fix-Commit und Retest
- `NOT RUN` Prüfungen
- offene Risiken und erforderliche menschliche Entscheidung
