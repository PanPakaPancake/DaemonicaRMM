# Roadmap und Entwicklungsreihenfolge

## Leitlinie

Zuerst werden die technischen Grundlagen und risikoreichen Machbarkeitsnachweise erbracht. Danach werden abhängige Funktionsmodule in vertikalen, testbaren Scheiben gebaut. Ein grafisches Modul ohne funktionierende Backend- und Sicherheitslogik gilt nicht als geliefert.

## Phase 0 – Spezifikation und technische Machbarkeit

**Ergebnisse:**
- Projektrepository und Dokumentationsbasis
- ADRs für offene Hochrisikoentscheidungen
- Prototyp PostgreSQL RLS + Connection Pool + Tenant Context
- Prototyp Agent Enrollment und PKI
- Prototyp gRPC/HTTP2 plus WebSocket-Fallback
- Prototyp Browser Remote Control / WebRTC / TURN
- Prototyp Plugin-Sandbox (WASM und native separate process)
- Entscheidung zu Windows-Signing-Eligibility
- Lastmodell für 10.000 Agents und gleichzeitige Sessions

**Gate:** Keine großen Funktionsimplementierungen, bis die kritischen Architekturannahmen geprüft oder als akzeptiertes Restrisiko durch den Projektverantwortlichen dokumentiert sind.

## Phase 1 – Core und Sicherheitsfundament

Detailplan mit Reihenfolge und Meilensteinen: `docs/product/PHASE1_PLAN.md`; offene Entscheidungen: `docs/adr/PHASE1_DECISIONS.md`.

- Go modularer Monolith und React SPA Grundgerüst
- PostgreSQL, sqlc, pgx, Goose
- Identity & Access, MFA, RBAC, Service Accounts
- Tenant Context und RLS
- API-first / OpenAPI
- Audit und Outbox
- interne PKI, Enrollment und Gerätezertifikate
- Docker Compose / lokale persistente Volumes
- CI/CD und Security Gates

**Gate:** Cross-Tenant-Negativtests, Auth- und Sessiontests, Migrationstests und sichere Grundinstallation erfolgreich.

## Phase 2 – Windows Agent und Geräteverwaltung

- Windows x64 Rust-Service
- Tauri-2-GUI und Endanwender-/Adminmodus
- TPM bevorzugte Schlüsselablage; sicherer Fallback
- Tamper Protection und kontrollierte TP-Freigabe
- Enrollment, Heartbeat, Capabilities und Agent-Versionierung
- Inventarisierung und lokale Diagnose

**Gate:** Installation, Upgrade, Deinstallation, Offline-/Recovery-Szenarien und Autorisierung nachgewiesen.

## Phase 3 – Monitoring und Job-System

- Sensorprofile mit hierarchischer Vererbung (MSP → Kunde → Gruppe → Gerät)
- native Windows-Sensoren und PowerShell-Custom-Sensoren
- lokale kritische Erkennung, zentralisierte Policies und Korrelation
- Batch-Telemetrie; kritische Events priorisiert/schnell
- PostgreSQL-Zeitreihen mit Partitionierung und Retention
- interne Jobs, Agent Command Queue und Outbox als getrennte Domänen
- idempotente Verarbeitung, Leases, Retries, Dead-Letter-Behandlung

**Gate:** Lasttests für Telemetrie, Offline-Warteschlange und Tenant-Isolation.

## Phase 4 – Patch und Software

- Windows Patch Management
- lokales Paket-Repository
- Software Deployment und Status
- Maintenance Windows, Reboot-Regeln und Audit

## Phase 5 – Browser Remote Control

- Session Manager und Signalisierung
- WebRTC-Screen-Stream und Input-Kanal
- selbst gehostetes TURN/Relay
- Relay-only als Standard; direkte P2P-Option nur bei expliziter MSP-Aktivierung und Sicherheitsnachweis
- Browser-Client ohne separate Techniker-App
- Zustimmung / Unattended Policy, Audit, zentraler Sitzungsabbruch
- Tests für Windows Secure Desktop/UAC und reale Netzwerkbedingungen

**Gate:** Performance, Latenz, Bandbreite, Browserkompatibilität, sichere Sitzungseröffnung und Plattformberechtigungen nachgewiesen.

## Phase 6 – Portal, Notification und Reporting

- MSP-/Techniker-/Kundenansichten
- Deutsch und Englisch
- SMTP und optionale Graph-Anbindung
- grafischer Notification- und Report-Designer
- dynamische Vorlagenregeln nach SLA, Tags, Kundeneigenschaften und Sprache
- hierarchische Vorlagenvererbung mit Simulation und Konfliktprüfung
- HTML-Mail, PDF, Webbericht, CSV

## Phase 7 – Security Operations und Automation

- Vulnerability Management im festgelegten 1.0-Umfang
- Security Incident Center
- Severity, Zuweisung, optionales Escalation, Evidence
- Policy Engine und regelbasierte Alert-Entscheidung
- visueller Workflow Designer
- MCP Server optional/deaktiviert, initiale Tools begrenzt
- eingehende/ausgehende Webhooks und Integrationen

**Gate:** Kritische Aktionen nur über definierte Actions, Scopes, Approvals und Audit. Kein generischer Codeausführer im Workflow/MCP.

## Phase 8 – Plugins, Migration und Offboarding

- lokales Plugin-Repository
- Publisher Signatures + lokale Freigabe
- WASM Standard-Runtime; native Plugin-Isolation
- Endpoint/Server/Network Collector Berechtigungsmodelle
- CSV Import Wizard / Dry-Run / Konfliktmanagement
- Customer Offboarding Wizard und Datenexport

## Phase 9 – Release-Härtung

- vollständige Dokumentation und SBOM
- Abhängigkeits-/Lizenzprüfung
- Release- und Signierungsprozess
- Deployment auf frischer Ubuntu-VM
- Restore-Test aus VM-/Host-Backup (keine eigene Backup Engine)
- Lasttests und dokumentierte Kapazitätsgrenzen
- Security Gate 6 und vollständige Testevidenz

## Nach 1.0

- Linux Agent: Ubuntu LTS / Debian Stable, x86_64 und ARM64 früh nativ
- macOS Agent: zurückgestellt bis Signierung/Notarisierung kostenfrei oder finanziert möglich ist
- Netzwerkmanagement und interaktive Topologie
- öffentlicher Plugin Marketplace
- mobile Technician-/Customer-Apps
- zusätzliche Remote-Control-Funktionen
- HA erst bei konkretem Bedarf; keine aktuelle 1.0-Anforderung

## Keine Kalenderdaten

Die Phasen sind Abhängigkeiten und Reihenfolge, keine Zeit- oder Lieferterminzusage. Fortschritt wird anhand nachgewiesener Gates gemessen.
