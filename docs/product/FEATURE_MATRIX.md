# Feature Matrix und Releaseumfang

**Prinzip:** Beschlossene 1.0-Funktionen bleiben im Zielumfang. „Begrenzter Erstumfang“ bedeutet bewusst reduzierte Tiefe, nicht bloß ein Platzhalter-Menü. Plattformen und Erweiterungen werden nach Abhängigkeiten sequenziert.

Legende: **1.0** = initialer Releaseumfang; **1.x** = frühe Folgeausbaustufe; **später** = Roadmap ohne 1.0-Verpflichtung; **offen** = vor Umsetzung nachzuweisen oder zu entscheiden.

| Domäne / Funktion | Ziel | Umfang / Hinweis |
|---|---|---|
| Go-Backend, modularer Monolith | 1.0 | Go, Chi v5, definierte Modulinterfaces |
| React-Webportal | 1.0 | React, TypeScript, Vite, SPA |
| Designsystem | 1.0 | shadcn/ui + Base UI, Tailwind v4; eigener Styleguide |
| API-first / REST | 1.0 | OpenAPI-Vertrag, versionierte API |
| PostgreSQL / sqlc / pgx / Goose | 1.0 | Shared Schema, RLS, versionierte SQL-Migrationen |
| Identity & Access | 1.0 | Benutzer, MFA, RBAC, Service Accounts, persönliche API-Tokens |
| OAuth 2.0 | 1.0 | kurzlebige opake Tokens; konkrete Laufzeit noch festzulegen |
| Interne PKI | 1.0 | Root-/Intermediate-CA, externe Provider optional |
| Agent Enrollment / Geräteidentität | 1.0 | TPM bevorzugt; abgesicherter Fallback |
| Windows Agent x64 | 1.0 | Rust-Service + vollständige Tauri-2-GUI |
| Windows ARM64 | 1.0/Frühphase | architektonisch berücksichtigen und möglichst früh nativ unterstützen |
| Windows x86 | nicht geplant | nicht für 1.0 vorgesehen |
| Windows Server Core | 1.0 | Service-Funktionen ohne GUI |
| Tamper Protection | 1.0 | strenger Schutz; Portal und TP-Kennwort-Freigaben |
| Linux Agent | 1.x | Ubuntu LTS + Debian Stable; x86_64, ARM64 früh nativ |
| macOS Agent | zurückgestellt | LaunchDaemon + Tauri Companion geplant; Signierung/Notarisierung muss kostenfrei möglich sein oder finanziert werden |
| Monitoring / Inventar | 1.0 | hierarchische Sensorprofile, lokale kritische Erkennung, zentrale Auswertung |
| Custom Sensors | 1.0 | PowerShell auf Windows; spätere Bash/Python-Provider; SDK dokumentiert |
| PostgreSQL-Zeitreihen | 1.0 | native Partitionierung; Performance durch Lasttests nachweisen |
| Patch Management | 1.0 | Windows, Richtlinien, Wartungsfenster, Neustarts, Compliance |
| Software Deployment | 1.0 | lokales Repository, Paketverteilung, Status und Audit |
| Offline Agent Commands | 1.0 | Verhalten konfigurierbar je Auftragstyp |
| Job Queue / Outbox | 1.0 | PostgreSQL, logisch getrennte Tabellen/Lebenszyklen |
| Browser Remote Control | 1.0 | eigene WebRTC-basierte Engine, selbst gehosteter Relay, POC-Pflicht |
| Remote File Transfer | später | zunächst nicht Kernabnahme |
| Network Management / Topology | später | Discovery, SNMP, LLDP/CDP, VLAN-Ansichten etc. |
| Vulnerability Management | 1.0 begrenzt | Datenquellen/Scans und Risikodarstellung; Umfang und SignPath-Eignung beachten |
| Security Incident Management | 1.0 | Detection bis Closure, Evidence, Severity, optionales Escalation |
| Policy Engine | 1.0 | Checks, Alerting und erlaubte Actions getrennt |
| Workflow Designer | 1.0 begrenzt | visueller Node-Editor: Trigger, Conditions, Actions, Branching, Wait, Retry, Approvals, Test/History |
| Notification & Report Designer | 1.0 | Widgets, Variablen, Layout, dynamische Regeln und Vorlagenvererbung |
| SMTP | 1.0 | frei konfigurierbar, kundeneigener Mailserver |
| Microsoft 365 / Graph Mail | 1.0 optional | Kunde stellt Tenant, App und Berechtigungen; nicht zwingend |
| Webhooks | 1.0 | eingehend und ausgehend, Auth, Replay-Schutz, Dedupe |
| MCP Server | 1.0 optional | deaktiviert; initial überwiegend Read-only + sichere freigegebene Aktionen |
| Plugin Repository | 1.0 | lokal, Signatur + lokale Freigabe |
| WASM Plugin Runtime | 1.0 Basis | Sandbox/Capabilities; durch POC nachweisen |
| Native Plugins | 1.0 eingeschränkt | getrennte Prozesse, Sandbox; kein Agent-SYSTEM-Prozess |
| Endpoint-/Server-/Collector-Plugins | 1.0 Architektur | drei getrennte Ausführungsziele und Permission-Modelle |
| Öffentlicher Plugin Marketplace | später | niemals Voraussetzung für lokales Plugin-System |
| CSV Migration Wizard | 1.0 | Kunden, Standorte, Geräte, Benutzerzuordnung, Tags, Custom Fields, Netzwerkdaten/IPs |
| Direkte RMM-Migrationen | später | NinjaOne, Atera etc. als mögliche Connectoren |
| Customer Offboarding Wizard | 1.0 | Export, Abhängigkeiten, Widerruf, Retention/Hold, kontrollierte Löschung |
| Backup Monitoring | 1.0 begrenzt | externe Backup-Produkte überwachen; keine eigene Backup-Engine |
| Eigene Backup Engine | später / nicht geplant | VM-/Host-Backup wird vorausgesetzt und dokumentiert |
| Mobile Technician/Customer Apps | später | nur vormerken; keine mobile Entwicklung in 1.0 |
| HA / Cluster | nicht 1.0 | Single-VM-Betrieb; Architektur modular halten |
| Kubernetes | nicht 1.0 | Docker Compose ist Standard |

## Release-Prinzipien

- Windows x64 ist die primäre Agent-Plattform für 1.0.
- Linux folgt nach dem Windows-Kern in einer frühen 1.x-Ausbaustufe.
- macOS ist zurückgestellt, bis eine tragfähige kostenlose Signierungs-/Notarisierungsoption oder Finanzierung vorliegt.
- Die Reihenfolge darf nicht so interpretiert werden, dass Sicherheits- und Qualitätsanforderungen reduziert werden.
- Features können nur dann aus einem Release verschoben werden, wenn eine bewusste Produktentscheidung dokumentiert wird.
- Ziel 10.000 Agents ist durch Lasttests nachzuweisen; es ist keine zugesicherte Kapazität einer einzelnen VPS.
