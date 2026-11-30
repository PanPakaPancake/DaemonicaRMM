# Modularchitektur und Domänengrenzen

## Grundregeln

- Modularer Monolith mit klaren fachlichen Domänen.
- Keine zyklischen Abhängigkeiten.
- Keine direkten Zugriffe auf interne Implementierungen anderer Module.
- Jedes Modul definiert öffentliche interne Interfaces und eigene fachliche Datenverantwortung.
- Cross-Module-Kommunikation synchron über Go-Interfaces oder asynchron über Domain Events.
- Domain Events werden über Transactional Outbox zuverlässig veröffentlicht.
- Keine direkten SQL-Änderungen an fremden Modultabellen.
- Gemeinsame Datenbanktransaktion nur, wenn fachlich erforderlich und dokumentiert.
- Module sollen später extrahierbar sein; eine frühe Microservice-Zerlegung ist ausdrücklich nicht gewünscht.

## Vorgesehene Domänen

| Modul | Hauptverantwortung |
|---|---|
| Identity & Access | Benutzer, MFA, Rollen, Service Accounts, Tokens, Sessions |
| Tenant Management | MSP-Kunden, Standorte, Hierarchien, Tags und Vertragsmerkmale |
| Device Management | Geräte, Enrollment, Agent-Lifecycle und Capabilities |
| PKI Management | CA, Zertifikate, Rotation, Revocation und Provider |
| Agent Gateway | gRPC-/WebSocket-Agent-Transporte und Protokollversionierung |
| Monitoring | Sensoren, Messwerte, lokale Events, Status und Korrelation |
| Policy Engine | Bedingungen, Richtlinien und zulässige Aktionen |
| Automation / Workflow | Visuelle Workflows, Jobsteuerung und Ausführungsstatus |
| Patch Management | Patchrichtlinien, Wartungsfenster, Status und Compliance |
| Software Deployment | Paketbibliothek, Installations-/Deinstallationsaufträge |
| Vulnerability Management | CVE-/KEV-/Risikoinformationen und betroffene Assets |
| Network Management | spätere Discovery, SNMP, Topologie, VLAN- und Netzwerkdaten |
| Asset Management | CMDB-Grunddaten und Inventarverknüpfungen |
| Security Integrations | AV-/EDR- und Security-Provider |
| Backup Monitoring | Statusintegration externer Backup-Produkte |
| Security Incident | Incident-Lifecycle, Evidence, Zuweisung und Response |
| Notification | E-Mail, In-App, Webhook und Benachrichtigungsregeln |
| Report Designer | Vorlagen, Widgets, Variablen, Renderer und Versand |
| Integration Framework | OAuth, API-Connectoren, eingehende/ausgehende Webhooks |
| MCP Gateway | optionaler MCP-Server und freigegebene Tools/Resources |
| Plugin Manager | Publisher Trust, lokale Freigabe, Registry und Runtime-Ziele |
| Audit | manipulationsnachweisbare Audit-Ereignisse und Audit-Export |
| Migration / Offboarding | CSV-Import, Konfliktauflösung, Datenexport und kontrollierte Löschung |

## Modulübergreifender Ablauf (Beispiel)

1. Monitoring erkennt einen Gerätefehler.
2. Monitoring persistiert Status und Domain Event in einer Transaktion.
3. Outbox Worker veröffentlicht das Event.
4. Policy Engine ermittelt, welche Checks/Benachrichtigungen/Actions gemäß SLA, Tags, Gerät und Richtlinie gelten.
5. Security Incident oder Alert-Modul erstellt/verknüpft einen Vorfall.
6. Notification/PSA Connector verarbeitet passende Zustellungen.
7. Workflow Engine führt nur registrierte und freigegebene Actions aus.
8. Audit speichert die relevanten Entscheidungen und Aktionen.

## Ownership

Jede Domäne besitzt ihre Tabellen und Migrationen logisch. Gemeinsame Tabellen erfordern ein dokumentiertes Ownership-Modell. Fremdmodule greifen nicht direkt schreibend zu.
