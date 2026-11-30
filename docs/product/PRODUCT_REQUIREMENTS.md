# Product Requirements – DaemonicaRMM

**Status:** Beschlossene Produktziele und initialer Umfang; technische Details werden durch Architektur- und ADR-Dokumente konkretisiert.  
**Sprache:** Deutsch als Standardsprache, Englisch vollständig ab Version 1.0.

## 1. Produktvision

DaemonicaRMM ist eine selbst gehostete, mandantenfähige Open-Source-RMM-Plattform für MSPs. Sie verbindet Geräteverwaltung, Monitoring, Patch- und Softwaremanagement, browserbasierte Fernwartung, Sicherheitsverwaltung und Automatisierung in einer modularen Plattform.

Das Produkt soll für ein kleines IT-Systemhaus einfach einführbar sein und langfristig Installationen mit bis zu 10.000 verwalteten Endgeräten unterstützen können. Die Zahl 10.000 ist ein Architektur- und Lasttestziel, keine aktuelle Leistungsgarantie.

## 2. Leitprinzipien

1. **Alles kann, nichts muss:** optionale Funktionen, sichere Standardwerte, geführte Assistenten.
2. **Self-hosted first:** Betrieb auf eigener Infrastruktur; kein Hersteller-Cloud-Zwang.
3. **Zero-Cost:** keine kostenpflichtigen Pflichtabhängigkeiten oder kostenpflichtigen Runtime-Dienste.
4. **Security by design:** mehrschichtige Sicherheit, Least Privilege, nachvollziehbare Autorisierung und Audit.
5. **MSP-first:** mandantenfähige Verwaltung mit sauberer Kundentrennung.
6. **API-first:** dokumentierte und versionierte Schnittstellen.
7. **Modularer Monolith:** klare fachliche Grenzen ohne frühe Microservice-Komplexität.
8. **Geführte UX:** Vorschau, Dry-Run, sichere Defaults, verständliche Erklärungen und Fehlerbehebung.
9. **Plattformbewusst:** gemeinsame Produktlogik, Betriebssystemfunktionen über Capabilities und Provider.
10. **Offen und kommerziell nutzbar:** AGPL-3.0-only; gewerbliche MSP-Nutzung durch Dritte ist erlaubt.

## 3. Zielgruppen

- Kleine und mittlere MSPs / IT-Systemhäuser
- Interne IT-Abteilungen mit mehreren Standorten oder Mandanten
- Techniker und Administratoren
- Kundenadministratoren und Endanwender im begrenzten Kundenportal
- Entwickler von Sensoren, Plugins und Integrationen

## 4. Produktdomänen

### 4.1 Plattformkern

- Installation, Konfiguration und Systemgesundheit
- Multi-Tenancy und Kunden-/Standortverwaltung
- Identity & Access: Benutzer, Rollen, MFA, Service Accounts
- interne PKI, Agent Enrollment und Zertifikats-Lifecycle
- Audit & Logging und Datenaufbewahrung
- API und Integrationsframework

### 4.2 Endpoint Management

- Agent-Lifecycle, Inventarisierung und Capabilities
- Monitoring und Custom Sensors
- Skriptausführung im ausdrücklich autorisierten Agent-Kontext
- Patch Management und Software Deployment
- Agent-Updates und Tamper Protection
- Remote Control im Browser

### 4.3 Security & Operations

- Security Incident Management
- Vulnerability Management mit CVE-/KEV-/Risikoinformationen
- AV-/EDR-Integrationen
- Backup Monitoring (keine eigene Backup-Engine in 1.0)
- Policy Engine und Automation
- Workflow Designer

### 4.4 Kommunikation und Reporting

- SMTP und optionale Microsoft-365-/Graph-Anbindung
- Notification- und Report-Designer
- ein- und ausgehende Webhooks
- optionale MCP-Schnittstelle
- CSV-Migration und geführtes Kunden-Offboarding

### 4.5 Erweiterbarkeit

- lokale Plugin-Bibliothek
- Sensor-Skripte und natives Sensor-SDK
- WASM-Plugins als Standard, native Plugins isoliert
- später öffentliche Community-Plugin-Plattform

## 5. Rollen und Perspektiven

- Plattformadministrator: Instanz, globale Einstellungen, externe Provider und MSP-Verwaltung.
- MSP-Administrator: Kunden, Techniker, Richtlinien, Vorlagen und Integrationen des eigenen MSP.
- Techniker: zugewiesene Kunden/Assets, Monitoring, Tickets/Incidents und autorisierte Aktionen.
- Kundenadministrator: begrenzte Sicht und Aktionen innerhalb des eigenen Mandanten.
- Endanwender: Status, Supportanfrage, freigegebene Benachrichtigungen und ggf. Zustimmung zu Remote-Sitzungen.
- Service Account / Integration: nicht-interaktive, eng begrenzte Maschinenidentität.

Die endgültige Rollenmatrix ist vor Implementierung in einem eigenen Berechtigungsmodell zu definieren. Keine Rolle darf nur durch UI-Ausblendung geschützt werden; Autorisierung erfolgt serverseitig.

## 6. UX-Anforderungen

- Geführte Wizards für Installation, Enrollment, M365, Mailserver, Offboarding, Migration und komplexe Policies.
- Sichere Standardprofile statt leerer, fehleranfälliger Konfiguration.
- Vorschau vor Massenänderungen und destruktiven Aktionen.
- Dry-Run bei Imports und Migrationsvorgängen.
- verständliche Erklärungen für technische Einstellungen.
- erweiterte Einstellungen optional einblendbar.
- klare Status-, Fehler-, Lade-, Leer- und Berechtigungszustände.
- barrierearmes, responsives Webportal; WCAG 2.2 AA ist das Ziel.

## 7. Datenschutz und externe Verbindungen

- Keine Telemetrie, Analytics oder Call-home-Funktion im Standardbetrieb.
- Keine externen Schriftarten, CDNs oder Tracking-Skripte.
- Externe Integrationen standardmäßig deaktiviert.
- Jede Verbindung dokumentiert Zweck, Ziel, Datenumfang, Aktivierungsweg und Deaktivierung.
- Betriebssystemupdates des Hosts sind von der Produkt-Egress-Policy getrennt; der Betreiber kann sie administrativ zulassen.
- Kundendaten verlassen die Installation nur im Rahmen ausdrücklich aktivierter Integrationen oder vom Betreiber konfigurierte Export-/Benachrichtigungswege.

## 8. Datenaufbewahrung

Vorgegebene Profile:

- Standardbetrieb
- Erhöhte Sicherheitsanforderungen
- Kurze Datenaufbewahrung
- Individuelles Unternehmensprofil

Startwerte aus den bisherigen Projektentscheidungen:

| Datenkategorie | Startwert |
|---|---:|
| Security Audit Logs | 12 Monate |
| Detaillierte technische Logs | 90 Tage |
| Incident-Beweismaterial | 12 Monate nach Abschluss |
| Monitoring-Messwerte | konfigurierbar |
| Operational History | konfigurierbar |

Die Profile und konkreten Fristen müssen auf rechtliche, vertragliche und betriebliche Anforderungen geprüft werden. Eine Aufbewahrungsfrist ist keine rechtliche Beratung.

## 9. Nicht-Ziele für den initialen Umfang

- keine eigene Backup-/Restore-Engine
- keine verpflichtende HA-/Cluster-Architektur
- kein Kubernetes-Zwang
- keine verpflichtende Redis-, RabbitMQ-, NATS-, MinIO- oder externe Objektstorage-Instanz
- kein eigenes SIEM/SOC als Ersatz für spezialisierte Produkte
- keine mobilen Apps in 1.0
- keine öffentliche Plugin-Marketplace-Abhängigkeit
- keine verpflichtende externe KI-/MCP-Nutzung
- keine kostenpflichtige Pro-Edition oder künstlich gesperrte Kernfunktionen

## 10. Abnahmekriterien auf Produktebene

Version 1.0 ist erst releasefähig, wenn der in `docs/product/FEATURE_MATRIX.md` definierte 1.0-Umfang umgesetzt und geprüft ist, die mandantenübergreifenden Sicherheitstests erfolgreich sind, die Installations- und Betriebsdokumentation vorliegt, die verpflichtenden Security Gates geschlossen sind und die Release-Artefakte reproduzierbar, nachvollziehbar und gemäß Code-Signing-Policy veröffentlicht werden können.
