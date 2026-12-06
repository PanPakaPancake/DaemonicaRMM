# DaemonicaRMM

**Self-hosted Open-Source Remote Monitoring & Management für MSPs.**

> **Leitprinzip:** Alles kann, nichts muss. Sichere Standardwerte, modulare Funktionen und optionale Integrationen – ohne verpflichtende Hersteller-Cloud und ohne kostenpflichtige Laufzeitabhängigkeiten.

**Lizenzziel:** `AGPL-3.0-only`  
**Dokumentationsstatus:** Architektur- und Produktentwurf auf Basis der gemeinsam getroffenen Projektentscheidungen.  
**Produktstatus:** Konzept / noch nicht als produktionsreif implementiert oder validiert.

## Was DaemonicaRMM werden soll

DaemonicaRMM ist eine selbst gehostete, mandantenfähige RMM- und MSP-Managementplattform. Der initiale Schwerpunkt liegt auf Windows-Endgeräten und einem professionell betreibbaren Single-Server-Deployment. Linux folgt als nächste Desktop-/Serverplattform; macOS bleibt bis zur Klärung einer kostenfreien Signierungs- und Notarisierungsmöglichkeit zurückgestellt.

Geplante Kernbereiche:

- Mandanten-, Benutzer-, Rollen- und Berechtigungsverwaltung
- Agent-Enrollment, Geräteidentität, PKI und Tamper Protection
- Monitoring, Inventarisierung, Patch Management und Software Deployment
- Browserbasierte, selbst gehostete Remote Control
- Policy Engine, Job Queue und grafischer Workflow Designer
- Security Incident Management und Audit
- Notification- und Report-Designer
- Webhooks, optionale Integrationen und optionaler MCP-Server
- lokales Plugin-Repository und späterer Community-Katalog

## Verbindliche Grundsätze

1. **Self-hosted first:** Eine Installation muss ohne Hersteller-Cloud funktionieren.
2. **Zero-cost dependencies:** Keine verpflichtenden kostenpflichtigen Bibliotheken, SaaS-Dienste, Laufzeitkomponenten oder API-Anbieter.
3. **Security by design:** Mandantentrennung, Least Privilege, nachvollziehbare Freigaben und dokumentierte Sicherheitsprüfungen sind Pflicht.
4. **API-first:** Schnittstellenverträge werden vor Implementierung festgelegt.
5. **Modularer Monolith:** Klare fachliche Grenzen ohne verfrühte Microservice-Komplexität.
6. **Optionalität:** Externe Integrationen und erweiterte Funktionen bleiben standardmäßig deaktiviert, soweit sie nicht für den Kernbetrieb benötigt werden.
7. **Geführte Bedienung:** Komplexe Aufgaben werden mit Wizards, Vorschauen, sicheren Defaults und verständlichen Fehlern vereinfacht.
8. **Qualität vor Geschwindigkeit:** Kein Feature gilt ohne Tests, relevante Sicherheitsprüfungen und Dokumentation als fertig.

## Dokumentation navigieren

| Dokument | Zweck |
|---|---|
| [`CLAUDE.md`](CLAUDE.md) | Verbindliche Arbeitsregeln für Claude Code |
| [`docs/product/PRODUCT_REQUIREMENTS.md`](docs/product/PRODUCT_REQUIREMENTS.md) | Produktanforderungen und Funktionsumfang |
| [`docs/product/FEATURE_MATRIX.md`](docs/product/FEATURE_MATRIX.md) | Releaseumfang und Prioritäten |
| [`docs/product/ROADMAP.md`](docs/product/ROADMAP.md) | Entwicklungsreihenfolge und Gates |
| [`docs/architecture/SYSTEM_ARCHITECTURE.md`](docs/architecture/SYSTEM_ARCHITECTURE.md) | Gesamtarchitektur und Technologieentscheidungen |
| [`docs/architecture/MODULES.md`](docs/architecture/MODULES.md) | Modulgrenzen und Verantwortlichkeiten |
| [`docs/security/SECURITY_BASELINE.md`](docs/security/SECURITY_BASELINE.md) | Verbindliche Sicherheitsbasis |
| [`docs/security/THREAT_MODEL.md`](docs/security/THREAT_MODEL.md) | STRIDE, Attack Trees und Vertrauensgrenzen |
| [`docs/security/SECURITY_GATES.md`](docs/security/SECURITY_GATES.md) | Feste Prüfzeitpunkte im Entwicklungsprozess |
| [`docs/quality/QUALITY_STRATEGY.md`](docs/quality/QUALITY_STRATEGY.md) | Testebenen und Qualitätsnachweise |
| [`docs/release/ZERO_COST_POLICY.md`](docs/release/ZERO_COST_POLICY.md) | Kosten- und Abhängigkeitsrichtlinie |
| [`docs/design/DESIGN_GUIDE.md`](docs/design/DESIGN_GUIDE.md) | Verbindlicher visueller Designleitfaden |
| [`docs/adr/ADR_INDEX.md`](docs/adr/ADR_INDEX.md) | Architekturentscheidungen und offene Punkte |

## Projektressourcen und erste Betriebsumgebung

Für die initiale Entwicklung sind vorgesehen:

- GitHub als Quellcode-, Issue-, Review- und Release-Plattform
- eine eigene Domain für Portal, API, Dokumentation und Relay-Endpunkte
- die vorhandene Hostinger-VPS als Entwicklungs- und Pilotumgebung
- Ubuntu und Docker Compose für den Single-Server-Betrieb
- lokale persistente Speicherung auf dem Host
- Let's Encrypt für TLS, sofern die Domain öffentlich erreichbar ist

Die konkrete VPS-Größe, Domain und DNS-Namen sind noch nicht in dieser Dokumentation festgelegt. Keine Zugangsdaten oder privaten Schlüssel in dieses Repository einchecken.

## Code-Struktur (ab Phase 1)

| Ordner | Inhalt |
| --- | --- |
| `server/` | Go-Server (modularer Monolith, Chi v5) |
| `web/` | Weboberfläche (React, TypeScript, Vite) |
| `agent/` | Rust-Workspace für Agent-Bausteine; zurzeit nur ein Test-Agent |
| `tools/` | Prüfwerkzeuge der CI (Lizenzen, externe Ressourcen) |
| `poc/` | Prototypen aus Phase 0; kein Produktcode |

Lokale Prüfung (Go 1.27, Node.js 24, Rust laut `agent/rust-toolchain.toml`):

```bash
cd server && go test -race ./...
cd web && npm ci && npm run lint && npm test && npm run build
cd agent && cargo clippy --all-targets -- -D warnings && cargo test
```

Welche Prüfungen die CI ausführt, steht in `docs/quality/CI_PIPELINE.md`. Beiträge: `CONTRIBUTING.md`.

## Wichtiger Statushinweis

Dieses Repository ist eine **Spezifikationsbasis**, keine Behauptung, dass Funktionen bereits implementiert, sicherheitstechnisch verifiziert oder für 10.000 Geräte leistungsgetestet sind. Das Ziel von 10.000 verwalteten Endgeräten pro Installation ist ein Architektur- und Lasttestziel, keine Kapazitätsgarantie für die vorhandene VPS.

## Lizenz

DaemonicaRMM steht unter der GNU Affero General Public License v3.0 (`AGPL-3.0-only`). Der vollständige offizielle Lizenztext liegt in [`LICENSE`](LICENSE). Begründung und Konsequenzen: [`docs/adr/ADR-0002-agpl-3-only.md`](docs/adr/ADR-0002-agpl-3-only.md).
