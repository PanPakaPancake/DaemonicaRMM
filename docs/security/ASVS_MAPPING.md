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

## Stand M5 Teil 1 (2026-12-07): Authentifizierung und Sitzungen

Nur die in Teil 1 umgesetzten Anforderungen; vollständige Bewertung von V6/V7 mit Abschluss von M5. Status nach Mapping-Prozess oben.

| ASVS 5.0 | Kurzfassung | Status | Nachweis |
| --- | --- | --- | --- |
| 6.1.1, 6.3.1 | Schutz gegen Raten und Credential Stuffing dokumentiert und umgesetzt | Implemented | ADR-0024, D-12; `identity.TestLockout`, `httpapi.TestLoginRateLimitPerIP` |
| 6.1.2, 6.2.11 | Kontextwörter im Passwort verboten | Implemented | `password.TestPolicy`, `identity.TestSetupFlow` |
| 6.2.1, 6.2.9 | mindestens 15, bis 256 Zeichen | Implemented | `password.TestPolicy` |
| 6.2.2, 6.2.3 | Passwort ändern mit aktuellem Passwort | Implemented | `identity.TestChangePassword` |
| 6.2.4 | Abgleich mit häufigen Passwörtern | Implemented (Top-Liste < 15 Zeichen durch Mindestlänge abgedeckt) | `password.TestPolicy` |
| 6.2.5, 6.2.8 | keine Zeichenklassen-Pflicht, exakter Vergleich | Implemented | `password.TestHashVerify` |
| 6.2.10 | kein Zwangswechsel | Implemented | (kein Ablauf im Modell) |
| 6.2.12 | Abgleich mit geleakten Passwörtern | Exception (offen, R-033) | – |
| 6.3.2 | keine Standardkonten | Implemented | Ersteinrichtung mit Code, `identity.TestSetupFlow` |
| 6.3.3 | MFA | Designed (Teil 2) | Sitzungszustand `mfa_enrollment_required`, `httpapi.TestAuthFlowHTTP` |
| 6.3.8 | keine Rückschlüsse auf gültige Namen | Implemented (Zeitverhalten nicht gemessen) | `identity.TestEveryFailurePathHashes`, `httpapi.TestAuthFlowHTTP` |
| 6.4.1 | Einrichtungscode zufällig, kurzlebig, einmalig | Implemented | `identity.TestSetupFlow`, `identity.TestSetupRace` |
| 6.4.2 | keine Sicherheitsfragen | Implemented | – |
| 7.x Sitzungen | Zufallstoken, HttpOnly/Secure/SameSite, Leerlauf- und Maximalzeit, Widerruf, Sitzungsliste, Abmelden anderer Sitzungen | Implemented | `identity.TestLoginAndAuthenticate`, `TestIdleExtensionCapped`, `TestSessionsAreOwnerScoped`, `httpapi.TestCompleteSessionHTTP` |
| 3.5 (CSRF) | Herkunftsprüfung für verändernde Aufrufe | Implemented | `httpapi.TestCrossSiteRequestsRejected` |
