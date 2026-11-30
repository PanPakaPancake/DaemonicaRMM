# Integrationsframework

## 1. Leitprinzipien

- externe Integrationen standardmäßig deaktiviert.
- jede Integration individuell aktivieren und konfigurieren.
- minimale Berechtigungen und eindeutige Service Identity.
- Kundentenant und Credentials getrennt halten.
- Ziele, Zweck, Datenumfang, Frequenz und Egress dokumentieren.
- Zugangsdaten verschlüsselt speichern; Rotations- und Widerrufsweg.
- keine externe Verbindung bei deaktivierter Integration.

## 2. E-Mail

### SMTP

- Host/Port, TLS-Modus, Auth, From-Name/Address.
- pro MSP oder Mandant konfigurierbar.
- Testverbindung/Testmail.
- Credentials als Secret.

### Microsoft 365 / Exchange Online

- optionaler Microsoft Graph Connector.
- Kunde stellt M365-/Entra-Tenant und ggf. erforderliche Lizenzen/Berechtigungen.
- geführte Entra-App-Verbindung, Consent, Absenderpostfach, Test.
- Least Privilege; Möglichkeit zur Begrenzung auf dediziertes Benachrichtigungspostfach.
- keine M365-Anbindung erforderlich, wenn SMTP genutzt wird.

## 3. Webhooks

- incoming und outgoing.
- HMAC-SHA256 oder OAuth/mTLS je Connector.
- Zeitstempel, Event ID, Replay-Schutz und Dedupe.
- persistente Zustellwarteschlange und Retry.
- Outgoing URL-/DNS-/SSRF-Validierung.
- Incoming Schemas und Authentisierung.
- Events dürfen nur vorab registrierte, freigegebene Workflows/Actions starten.

## 4. PSA / externe Systeme

- Connector Framework für Ticketanlage, Statusupdates, Zuweisung und Rückmeldung.
- jede Verbindung scoped und tenant-bound.
- keine verpflichtende Verbindung.
- konkrete PSA-Connectoren werden nach Produktpriorität separat geplant.

## 5. MCP

- optional, standardmäßig deaktiviert.
- freischaltbar je KI-Client, User, Tenant und Scope.
- initial Read-only-Abfragen plus eng begrenzte, explizite Aktionen.
- kein direkter DB-Zugang.
- interne Application Interfaces verwenden.
- Audit jeder Tool-Ausführung.

## 6. Externes Egress-Inventar

Für jede Integration vor Release dokumentieren: Host/Domain, Port, Protokoll, Zweck, Datenfelder, Tenant Scope, Authentisierung, Aktivierungszustand, Disable-Verhalten und Verantwortlicher.
