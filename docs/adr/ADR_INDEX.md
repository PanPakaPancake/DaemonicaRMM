# Architecture Decision Records – Index

ADRs dokumentieren Entscheidungen, Kontext, Konsequenzen und spätere Änderungen. Beschlossene ADRs dürfen nicht stillschweigend geändert werden; eine Änderung erzeugt ein neues ADR, das das alte supersedet.

| ADR | Thema | Status |
|---|---|---|
| ADR-0001 | Zero-Cost & Self-Hosted First | Accepted |
| ADR-0002 | Lizenz AGPL-3.0-only | Accepted |
| ADR-0003 | Single-Host Docker Compose, kein HA/Kubernetes in 1.0 | Accepted |
| ADR-0004 | Go modularer Monolith | Accepted |
| ADR-0005 | React SPA und Frontend-Stack | Accepted |
| ADR-0006 | PostgreSQL Shared Schema + RLS | Accepted; Tenant-Context-PoC offen |
| ADR-0007 | sqlc + pgx und Goose | Accepted |
| ADR-0008 | Agent-/Browser-Kommunikation | Accepted; POC offen |
| ADR-0009 | Agent-Plattformstrategie | Accepted |
| ADR-0010 | Eigene browserbasierte Remote Control | Accepted direction; POC offen |
| ADR-0011 | Policy/Workflow und PostgreSQL Job Queue | Accepted |
| ADR-0012 | Plugin-/Sensorarchitektur | Accepted direction; Sandbox-POCs offen |
| ADR-0013 | Incident Management | Accepted |
| ADR-0014 | MCP optional | Accepted |
| ADR-0015 | E-Mail, Reports, Templates und Webhooks | Accepted |
| ADR-0016 | Security Gates und ASVS | Accepted |
| ADR-0017 | Koordiniertes Release/Kompatibilität | Accepted |
| ADR-0018 | CI/CD hybrid | Accepted |
| ADR-0019 | Code Signing / macOS Zurückstellung | Accepted strategy; SignPath eligibility open |
| ADR-0020 | UX/Branding | Accepted |
| ADR-0021 | Migration und Offboarding | Accepted |
| ADR-0022 | Signierter, verbindungsgebundener Tenant-Kontext (zu ADR-0006, O-001) | Accepted (2026-11-30, mit Auflagen für Phase 1) |
| ADR-0023 | Prozess-Sandbox für native Plugins (Windows LPAC + Job Object, Linux Landlock + seccomp; zu ADR-0012, O-007) | Accepted (2026-12-05, mit Auflagen vor der Umsetzung) |
| ADR-0024 | Identity, Anmeldung und Browser-Sitzungen (MSP als Mandant, globale Identity-Tabellen, Cookie-Sitzungen, CSRF über Fetch Metadata/Origin) | Proposed (2026-12-07) |
