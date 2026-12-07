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
| 6.3.3 | MFA | Implemented für TOTP (Teil 2a); Passkeys folgen in Teil 2b | `identity.TestMFALogin`, `identity.TestTOTPEnrollment`, `httpapi.TestMFAFlowHTTP` |
| 6.3.8 | keine Rückschlüsse auf gültige Namen | Implemented (Zeitverhalten nicht gemessen) | `identity.TestEveryFailurePathHashes`, `httpapi.TestAuthFlowHTTP` |
| 6.4.1 | Einrichtungscode zufällig, kurzlebig, einmalig | Implemented | `identity.TestSetupFlow`, `identity.TestSetupRace` |
| 6.4.2 | keine Sicherheitsfragen | Implemented | – |
| 7.x Sitzungen | Zufallstoken, HttpOnly/Secure/SameSite, Leerlauf- und Maximalzeit, Widerruf, Sitzungsliste, Abmelden anderer Sitzungen | Implemented | `identity.TestLoginAndAuthenticate`, `TestIdleExtensionCapped`, `TestSessionsAreOwnerScoped`, `httpapi.TestCompleteSessionHTTP` |
| 3.5 (CSRF) | Herkunftsprüfung für verändernde Aufrufe | Implemented | `httpapi.TestCrossSiteRequestsRejected` |

## Stand M5 Teil 2a (2026-12-07): TOTP und Wiederherstellungscodes

| ASVS 5.0 | Kurzfassung | Status | Nachweis |
| --- | --- | --- | --- |
| 6.5.1 | Einmal-Codes nur einmal gültig (TOTP-Zeitschritt, Wiederherstellungscode) | Implemented | `identity.TestMFALogin` |
| 6.5.2 | Wiederherstellungscodes ≥ 112 Bit, gespeichert als SHA-256 | Implemented | `recovery` Tests, `identity.TestTOTPEnrollment` |
| 6.5.3 | Zufall aus CSPRNG | Implemented | `totp.NewSecret`, `recovery.Generate` (`crypto/rand`) |
| 6.5.5 | TOTP-Gültigkeit 30 s, ±1 Schritt | Implemented | `totp` Tests |
| 6.5.8 | Serverzeit maßgeblich (Datenbankuhr) | Implemented | `identity/mfa.go` |
| 6.3.1, 6.3.5 | Schutz gegen Raten auch für den zweiten Faktor; Sperre stoppt Prüfung | Implemented | `identity.TestMFALockout`, `httpapi.TestMFAVerifyRateLimited` |
| 6.4.3 | Wiederherstellung ohne Umgehung der MFA (Codes; Admin-Reset folgt in Teil 3) | Partially Implemented | `identity.TestMFALogin` |
| 6.4.5, 7.5.1 | Änderungen an Faktoren nur nach frischer Bestätigung (Step-up 15 min) | Implemented | `identity.TestStepUp`, `httpapi.TestMFAFlowHTTP` |
| 7.2.4 | Neues Sitzungstoken nach abgeschlossener Authentifizierung | Implemented | `identity.TestTOTPEnrollment`, `httpapi.TestMFAFlowHTTP` |
| 7.4.3 | Andere Sitzungen enden, wenn der letzte Faktor entfernt wird | Implemented | `identity.TestStepUp` |
| 11.x / 14.x | TOTP-Geheimnis verschlüsselt (AES-256-GCM, Schlüssel außerhalb der DB, an Benutzer gebunden) | Implemented | `sealed` Tests, `identity.TestTOTPEnrollment`, `dbtests.TestIdentityGrants` |
