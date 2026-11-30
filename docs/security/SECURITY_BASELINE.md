# Security Baseline

**Verbindlich für Architektur, Implementierung, CI und Release.**

## 1. Standards

- STRIDE für Threat Modeling.
- Attack Trees für besonders kritische Flows.
- OWASP ASVS 5.0.0 Level 2 als Basis für Web/API.
- ausgewählte Level-3-Anforderungen für Identity, Tenant Isolation, PKI, Remote Control, Agent Enrollment/Updates, Plugin Sandbox und privilegierte Aktionen.
- Native Agents und Infrastruktur erhalten ergänzende OS-spezifische Kontrollen; keine pauschale ASVS-Zertifizierung behaupten.

## 2. Identity und Access

- MFA für privilegierte menschliche Konten.
- RBAC/Scopes und objektbezogene Autorisierung.
- Service Accounts getrennt von menschlichen Benutzern.
- OAuth 2.0 Client Credentials für M2M.
- kurzlebige opaque Access Tokens.
- persönliche API-Tokens nur scoped, benutzergebunden, begrenzt und widerrufbar.
- bevorzugt `private_key_jwt` oder mTLS, Client Secret nur als Kompatibilitätsoption.
- konkrete Token-Laufzeiten vor Implementierung festlegen.

## 3. Multi-Tenancy

- tenant_id nie aus untrusted Client Input als Berechtigungsgrundlage.
- serverseitig aus verifizierter Identität und Berechtigungen ableiten.
- DB RLS als zweite Schutzschicht.
- DB Runtime Role: kein Superuser, kein BYPASSRLS.
- tenant-scoped FKs.
- Pool-/Transaktionskontext sicher verwalten.
- Cross-Tenant-Negativtests für SELECT, INSERT, UPDATE, DELETE, JOIN, FK, SSE, WS, Jobs, Webhooks, MCP und Exporte.

## 4. PKI und Geräteschlüssel

- integrierte interne CA als Standard; externe PKI Provider optional.
- Root-/Intermediate-Trennung.
- Root Key besonders geschützt und möglichst offline.
- individuelle Geräteidentität und mTLS.
- Zertifikatsgültigkeit 90 Tage; Erneuerung um Tag 60 als Default; Betreiber darf Frist konfigurieren.
- zentrale Revocation muss sofort serverseitig greifen, nicht nur über CRL/OCSP-Wartezeit.
- TPM 2.0 bevorzugt; softwarebasierter OS Key Store mit restriktiven Zugriffsrechten als Fallback.

## 5. Agent und Tamper Protection

- minimale Rechte pro Komponente.
- Windows Service und GUI getrennte Prozesse.
- abgesicherte IPC mit Authentisierung und Autorisierung jeder privilegierten Aktion.
- TP-Kennwort gerätebezogen, rotierend, einmalig, 15 Minuten Gültigkeit als vorläufiger Standard.
- kein Passwort in Prozessargumenten, Logs oder Klartextspeicher.
- Portalweg und lokaler TP-Weg getrennt auditieren.
- Recovery-Prozess sicher spezifizieren.
- keine absolute Manipulationssicherheit gegenüber vollständig kompromittiertem Administrator/SYSTEM/Kernel behaupten.

## 6. Web und API

- HTTPS/TLS verpflichtend.
- CSRF, XSS, SSRF, SQLi, IDOR/BOLA und Authentifizierungsfehler testen.
- Input Validation serverseitig.
- sichere Session-/Cookie-Flags.
- Rate Limiting und Abuse Controls.
- Secrets nicht loggen.
- APIs und Streams immer serverseitig autorisieren.

## 7. Jobs und Ausführungen

- Job IDs, Tenant, Device, Actor/Service Identity und Scope.
- Priorität, Ablaufzeit, Idempotency und Status.
- Autorisierung vor Start erneut prüfen.
- Job-scoped Execution Authorization.
- normale Session-Erneuerung darf laufende autorisierte Tasks nicht ständig unterbrechen.
- ausdrücklicher Widerruf, Device Quarantine oder Security Kill Switch muss wirksam bleiben.
- sichere Abbruchpunkte für Installer/Transaktionen definieren.

## 8. Webhooks, MCP und Integrationen

- HMAC-SHA256/Provider-Auth, Timestamp, Event ID, Replay-Schutz.
- idempotente Verarbeitung.
- Outgoing Webhooks gegen SSRF schützen.
- eingehende Webhooks lösen nur registrierte, freigegebene Workflows/Actions aus.
- MCP standardmäßig deaktiviert, pro Client und Benutzer freigeben, Scopes und Audit.
- keine generischen Shell-/SQL-Tools.

## 9. Plugins

- Publisher-Signatur plus lokale Freigabe.
- WASM Standard; native getrennte Prozesse mit Sandbox.
- Default-deny Capabilities.
- drei Ausführungsziele getrennt.
- Laufzeit-, Speicher-, CPU- und Netzwerkgrenzen.
- Plugins sofort widerrufbar/sperrbar.

## 10. Audit und Evidence

- sicherheitsrelevante Ereignisse nachvollziehbar und manipulationsnachweisbar protokollieren.
- Zeitstempel UTC, Actor, Tenant, Asset, Action, Ergebnis und Correlation ID.
- Audit-Zugriffe selbst auditieren.
- Incident-Beweise verschlüsselt, hashverifiziert und unverändert aufbewahren.
- Standardaufbewahrung für Incident-Evidence: 12 Monate nach Abschluss, konfigurierbar.

## 11. Egress und Datenschutz

- Default-Deny für externe Verbindungen aus Produktdiensten.
- Integrationen standardmäßig deaktiviert.
- keine Telemetrie/Analytics/Call-home.
- Datenfluss und Egress-Änderungen dokumentieren.
- keine externen Fonts/CDNs.

## 12. Release Security

- SBOM und Dependency/License Scans.
- SAST, Secret Detection, Container Scan.
- reproduzierbare Build-/Provenance-Nachweise, soweit praktikabel.
- öffentlich vertrauenswürdige Authenticode-Signierung angestrebt über SignPath Foundation, Zulassung offen.
- macOS zurückgestellt bis kostenlose Signierung/Notarisierung verfügbar oder finanziert.
- Checksummen sind keine Authenticode-Signatur; Status transparent kommunizieren.

## 13. Keine externe Pentestpflicht für 1.0

Ein externer Penetrationstest ist keine zwingende 1.0-Freigabebedingung. Interne Threat Models, Security Gates, automatisierte Tests und Code Reviews bleiben verpflichtend. Externe Prüfungen können später freiwillig oder finanziert ergänzt werden.
