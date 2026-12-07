# Threat Model – Startversion

## 1. Methodik

- STRIDE für jede relevante Komponente und Vertrauensgrenze.
- Attack Trees für kritische Angriffsziele.
- Datenflussdiagramme und Trust Boundaries pflegen.
- Threat Model zu Beginn einer Phase und bei relevanten Architekturänderungen aktualisieren.
- Bedrohung, Voraussetzung, Auswirkung, vorhandene Kontrolle, Testnachweis und Restrisiko dokumentieren.

## 2. Schutzgüter (Assets)

- Kundendaten, Geräteinventar, Monitoring und Netzwerkinformationen
- Benutzeridentitäten, MFA-Faktoren, Sessions und API-Tokens
- Agent Private Keys und Zertifikate
- Root-/Intermediate-CA-Schlüssel
- Agent Update-Signiermaterial und Release-Artefakte
- Remote-Control-Sitzungen und Eingabekanäle
- Workflow- und Automation-Berechtigungen
- Plugin-Pakete und Herausgebersignierschlüssel
- Audit Logs und Incident Evidence
- Mail-/M365-/PSA-/Webhook-Credentials
- Datenbank und persistente Dateien

## 3. Bedrohungsakteure

- nicht authentifizierter Internetangreifer
- kompromittierter MSP-/Kundenbenutzer
- kompromittierter Service Account / Integration
- bösartiger oder kompromittierter Plugin-Herausgeber
- kompromittierter Endpoint oder lokaler Administrator
- Supply-Chain-Angreifer
- Fehlkonfiguration / Insiderfehler
- kompromittierte Host-/Container-Umgebung

## 4. Vertrauensgrenzen

- Browser ↔ API
- Tenant A ↔ Tenant B
- Go Application ↔ PostgreSQL/RLS
- API ↔ Agent Gateway
- Server ↔ Agent
- privilegierter Windows-Service ↔ Benutzer-GUI
- Plugin Runtime ↔ Hostfunktion
- Workflow Trigger ↔ Action Execution
- MCP Client ↔ MCP Gateway ↔ interne Module
- Webhook Provider ↔ eingehender Webhook
- App Container ↔ Host/Docker Runtime
- Remote Browser ↔ Session Manager ↔ Relay ↔ Agent

## 5. Initiale STRIDE-Fokusfälle

| Komponente / Flow | Beispiele für Bedrohungen | erforderliche Kontrollen / Tests |
|---|---|---|
| Multi-Tenancy | Tenant-ID-Manipulation, IDOR, Cross-Tenant JOIN/FK | RLS + Backend AuthZ + Cross-Tenant Negativtests |
| Login / OAuth | Credential Stuffing, Token Diebstahl, Scope Escalation | MFA, Rate Limit, opake Tokens, Revocation, Scope/RBAC Tests |
| Agent Enrollment | Rogue Agent, Replay, falsches Gerät | Enrollment Authorization, Geräteschlüssel, Zertifikat, Audit |
| PKI | CA-Key-Verlust, falsche Zertifikatsausstellung | Root/Intermediate Trennung, Zugriffskontrolle, Rotation, Revocation Tests |
| Agent Commands | Replay, Job-Mixup, falsche Tenant-Zuordnung | Signed/Authenticated channel, Job ID, Idempotency, scoped auth |
| Remote Control | unberechtigte Session, Session Hijack, Medienoffenlegung | AuthZ, kurzlebige Session, Zustimmung/Policy, E2E Media Crypto, Audit |
| Tamper Protection | Umgehung, Missbrauch des TP-Kennworts | Rotation, Einmalverwendung, Rate Limit, lokaler Recovery Test |
| Plugin Runtime | Sandbox Escape, Capability Abuse, Supply Chain | Signatur + lokales Trust, WASM/OS Sandbox, Resource Limits |
| Workflow Engine | unautorisierte Action, Replay, Tenant-Confusion | Allowlisted Actions, Versionierung, Approval, Tenant Scope |
| Audit-Log (M4) | Einträge ändern/löschen, Spuren verwischen, Geheimnisse im Log, Einträge für fremde Mandanten | nur anhängen (Spaltenrechte + Trigger), Hash-Kette je Mandant mit Prüffunktion, Geheimnis-Filter für Details, RLS; Restrisiko Superuser kürzt Kettenende (R-031) |
| Anmeldung und Sitzungen (M5, ADR-0024) | Passwort raten, Credential Stuffing, Benutzernamen ausforschen, Sitzung stehlen oder unterschieben, CSRF, Übernahme der Ersteinrichtung, Rechteausweitung über halb angemeldete Sitzungen | Argon2id, Kontosperre und IP-Grenze (D-12), einheitliche Fehler und Dummy-Hash, `__Host-`-Cookie mit HttpOnly/Secure/SameSite=Strict, Fetch-Metadata/Origin-Prüfung, Einrichtungscode (D-06), Sitzungen ohne MFA nur für Anmelde-Endpunkte; Restrisiken R-032 bis R-034 |
| Zweiter Faktor (M5 Teil 2a) | TOTP-Code raten oder wiederverwenden, Geheimnis aus Datenbank oder Sicherung lesen, Faktor mit gestohlener Sitzung entfernen, fremde App bei der ersten Anmeldung einrichten, Sitzungstoken aus der Zeit vor der MFA weiterverwenden | gemeinsamer Fehlversuchszähler und IP-Grenze, gespeicherter Zeitschritt, Wiederherstellungscodes nur als Hash und einmalig, Geheimnis AES-256-GCM mit Schlüssel außerhalb der DB, Step-up 15 min für Änderungen an Faktoren, neues Sitzungstoken nach der MFA, Audit jeder Änderung; Restrisiken R-035, R-036 |
| Hintergrundjobs / Outbox (M4) | Doppelausführung, veralteter Worker schreibt nach Lease-Verlust, Job im falschen Mandanten, Lesen fremder Nutzdaten über Queue-Funktionen | Lease + Fencing in derselben Transaktion, Inbox-Deduplizierung, Ausführung im signierten Tenant-Kontext des Jobs, `sys`-Funktionen ohne Nutzdaten, eigene Worker-Rolle ohne Tabellen-Schreibrechte; Tests inkl. Mutationstests |
| Webhooks | Spoofing, Replay, SSRF | Auth, Timestamp, Dedupe, Egress allowlist, URL/DNS Prüfung |
| MCP | Tool Misuse, Token Confusion, Privilege Escalation | OAuth Audience, Client Approval, narrow tools, Audit |
| CI/CD | kompromittierter Runner/Secrets/Build | isolierte Runner, PR separation, provenance, approvals |
| Deployment | Container Escape, Secret Leakage, ungeschützte DB | Hardening, network segmentation, least privilege, scans |

## 6. Attack Trees – initiale Zielstellungen

### A. Daten eines fremden Mandanten lesen oder verändern

Prüfpfade: manipulierte URL/Request/Tenant-ID; falscher Session-Kontext; Pool-Reuse; unsicherer JOIN; FK; Hintergrundjob; SSE/WS-Stream; Webhook/MCP-Tool; Export. Jeder Pfad benötigt Negativtests.

### B. Unberechtigten Remote-Zugriff erlangen

Prüfpfade: gestohlene Sitzung; zu breiter Techniker-Role; falsche Gerätezuordnung; manipuliertes Session Token; Signalisierungs-Replay; Relay-/ICE-Missbrauch; Benutzerzustimmung falsch interpretiert. Tests müssen kontrollierte Ablehnung zeigen.

### C. Privilegierte Agent-Aktion auslösen

Prüfpfade: manipuliertes Jobobjekt; falscher Scope; Workflow-Action Bypass; MCP-Tool; lokale IPC; TP-Kennwort-Missbrauch; Replay. Nur registrierte Actions und geprüfte Berechtigungen zulassen.

### D. Software/Plugin Update manipulieren

Prüfpfade: kompromittiertes Paketrepository; Signierschlüssel; Rollback; falsches Manifest; fehlende Integritätsprüfung. Herkunft, Signatur, Version und Hash vor Installation validieren.

## 7. Risikoregister

Siehe `RISK_REGISTER.md`. Initiale Risiken sind noch keine abgeschlossenen Findings.

## 8. Pflege

Ein Threat Model ist kein einmaliger Bericht. Jede Änderung an Authentifizierung, Autorisierung, Datenflüssen, Kryptografie, Agent-Privilegien, Remote Control, Workflow Actions, Plugin-Runtime oder externen Integrationen löst eine dokumentierte Neubewertung aus.
