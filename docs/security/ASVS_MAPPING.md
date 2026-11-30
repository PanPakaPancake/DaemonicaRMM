# OWASP ASVS Mapping

## Festlegung

- OWASP ASVS 5.0.0 Level 2 ist die verbindliche Basis für Webanwendung und API.
- Ausgewählte Level-3-Anforderungen gelten zusätzlich für kritische Bereiche: Identity, Authentifizierung, Mandantentrennung, privilegierte Aktionen, Remote Control, PKI/Secrets, Agent Enrollment/Updates und Plugin-Sandbox.
- Es wird keine Zertifizierung oder vollständige ASVS-Konformität behauptet, bevor alle Anforderungen systematisch bewertet und nachgewiesen wurden.
- Für native Windows-/Linux-/macOS-Agenten und Infrastruktur werden plattformspezifische Anforderungen ergänzt; ASVS deckt diese nicht vollständig ab.

## Mapping-Prozess

1. ASVS-Kontroll-ID und Originaltext erfassen.
2. Relevanz für DaemonicaRMM markieren (Applicable / Not Applicable / TBD).
3. Betroffene Module und Risiken zuordnen.
4. Technische Kontrolle definieren.
5. Test/Review-Evidence verlinken.
6. Status führen: Not Started / Designed / Implemented / Verified / Exception.
7. Jede Ausnahme begründen und menschlich freigeben lassen.

## Matrix (Arbeitsvorlage)

Die vollständige Kontrollmatrix wird beim Start aus der offiziellen ASVS-Version 5.0.0 übernommen und in einzelne Controls aufgeteilt. Die folgenden Bereiche sind Startprioritäten, kein Ersatz für die vollständige Liste:

| Bereich | Zielniveau | Relevante DaemonicaRMM-Module |
|---|---|---|
| Architecture / Threat Modeling | L2 + ausgewählte L3 | alle |
| Authentication | L2 + L3 | Identity & Access, MCP |
| Session Management | L2 + L3 | Portal, API, Remote Control |
| Access Control | L2 + L3 | Tenant, RBAC, RLS, Workflows |
| Validation / Encoding | L2 | API, Webhooks, Imports, Templates |
| Cryptography | L2 + L3 | PKI, OAuth, Agent, Remote Control |
| Error Handling / Logging | L2 | Audit, Backend, Agents |
| Data Protection | L2 + L3 | PostgreSQL, Secrets, Reports |
| Communications | L2 + L3 | gRPC, WebSocket, SSE, WebRTC |
| Malicious Code / Files | L2 + L3 | Plugins, Packages, Uploads |
| Business Logic | L2 + L3 | Policies, Job Queue, Workflow |
| API / Web Services | L2 + L3 | REST, Webhooks, MCP |
| Configuration | L2 | Docker, Reverse Proxy, Host |

Offizielle Quelle: <https://owasp.org/www-project-application-security-verification-standard/>. Die verwendete Version wird als Dependency-/Standardreferenz dokumentiert; spätere ASVS-Versionen werden kontrolliert aktualisiert.
