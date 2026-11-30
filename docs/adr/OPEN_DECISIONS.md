# Offene Architektur- und Produktentscheidungen

Diese Punkte sind bewusst nicht als abschließend gelöst dargestellt. Sie müssen vor der jeweiligen Implementierung in einem ADR/POC behandelt werden.

| ID | Thema | Klärung erforderlich |
|---|---|---|
| O-001 | PostgreSQL Tenant Context | Manipulationsresistentes Verfahren, Pool-Sicherheit und RLS-Policies prototypisieren. Stand 2026-11-30: PoC A durchgeführt, ADR-0022 am 2026-11-30 freigegeben (Accepted); Auflagen (Schlüsselrotation, Systemjobs, Partitionen, sqlc) in Phase 1 |
| O-002 | SignPath Foundation | Schriftliche Eligibility-Klärung wegen Vulnerability-/Network-Management-Funktionen |
| O-003 | Windows Release Signing | Fallback/Releasepolitik falls kostenlose Signierung nicht genehmigt wird |
| O-004 | WebRTC/Remote Control | WebRTC Library, Capture APIs, Codecs, Browsermatrix, UAC, TURN und Lasttests |
| O-005 | Remote P2P | genaue Opt-in-Einstellung, Datenschutz/öffentliche IP-Offenlegung und Fallback |
| O-006 | WASM Runtime | konkrete freie Runtime, Host ABI, Sandbox und Performance. Stand 2026-11-30: PoC G empfiehlt wasmtime für Agent/Collector und wazero für Go-Server-Plugins; Host-ABI (Component Model/WIT) offen; Entscheidung steht aus |
| O-007 | Native Plugin Sandbox | OS-spezifische Process Sandbox für Endpoint/Server/Collector. Stand 2026-11-30: PoC G mit Kindprozess unter Linux (rlimit, NO_NEW_PRIVS, eigener Benutzer); Windows (AppContainer/LPAC, Job Object) nur als Studie |
| O-008 | OAuth Token TTL | konkrete Laufzeit und Revocation Cache Policy |
| O-009 | OpenAPI Toolchain | Generatoren müssen OpenAPI 3.2.x unterstützen; exakte Version pinnen |
| O-010 | SLA-/Policy Konflikte | Mehrfachgruppen, Priorität, kombinierte Regeln, Fallback eindeutig festlegen |
| O-011 | Report Template Inheritance | konkrete Prioritäten zwischen MSP, Regeln, Kunde und Einzelfall |
| O-012 | TP Recovery | sicherer Offline Recovery-/Deinstallationsprozess |
| O-013 | Linux Runtime | systemd sandbox, User, Capabilities, Key Store/TPM je Distro |
| O-014 | macOS Signierung | nur bei kostenloser Förderung/Finanzierung wieder aufnehmen |
| O-015 | Restore | konkretes Veeam/Hostinger-/PostgreSQL-Verfahren und Restore-Test |
| O-016 | 10k Agent Capacity | realistisches Lastprofil und Zielhardware bestimmen |
| O-017 | Workflow Execution | Persistenzmodell, Race Conditions, Approval Timeout, Cancellation definieren. Stand 2026-11-30: Queue-Grundlage (Leases, Fencing, Retry, Dead Letter, Offline-Ablauf) in PoC C geprüft; Workflow-Persistenz, Approval Timeout und Cancellation weiter offen |
| O-018 | External Integrations | konkrete Connectoren priorisieren; Berechtigungsumfang dokumentieren |
| O-019 | Contributor workflow | DCO/CLA und Governance vor externen Beiträgen festlegen |
| O-020 | Exact retention profiles | konkrete Fristen je Profil und Datenkategorie rechtlich/operativ bewerten |

Keine dieser Entscheidungen darf durch Claude stillschweigend festgelegt werden, sofern sie sicherheits- oder kostenrelevant ist.
