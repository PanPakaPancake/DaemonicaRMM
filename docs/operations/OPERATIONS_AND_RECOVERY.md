# Betrieb und Wiederherstellung

## 1. Erstinstallation

- geführte Installation auf Ubuntu.
- Docker Compose als Standard.
- initiale Domain-/TLS-Konfiguration.
- initiale Administratoridentität und MFA.
- interne PKI initialisieren.
- lokale persistente Volumes anlegen.
- externe Integrationen standardmäßig deaktiviert lassen.
- Installation Health Checks und sichere Defaults prüfen.

## 2. Betrieb

- Gesundheitsstatus für Container und Dienste.
- strukturierte Logs und Audit Events.
- Log Rotation und begrenzte Speicherbelegung.
- Ressourcen- und Queue-Monitoring.
- TLS-/Zertifikatsstatus.
- Egress-Inventar und Integrationsstatus.
- keine Telemetrie nach außen.

## 3. Backup

Version 1.0 enthält keine eigene Backup-Engine. Betreiber sichern die komplette VM/den Host mit ihrer vorhandenen Backup-Lösung (z. B. Veeam oder vergleichbar).

Wichtig:
- PostgreSQL-Konsistenz im Container-/VM-Setup konkret prüfen.
- Snapshot-/Application-Aware-/WAL-Verfahren nach Backup-Produkt dokumentieren.
- lokale Dateien und Volumes müssen vollständig erfasst werden.
- Recovery-Prozedur und Wiederherstellung auf frischer VM testen.
- Backup erfolgreich ≠ Restore erfolgreich.

## 4. Recovery

- Dokumentierter Restore-Ablauf aus VM-Backup.
- Host/Compose-Version und Konfiguration rekonstruierbar.
- Secrets/CA-Key-Recovery gesondert absichern.
- nach Restore: DB-Integrität, RLS, Zertifikate, Agent Connections, Queue, Audit und Relay prüfen.
- kompromittierte Keys können widerrufen/rotiert werden; Restore eines kompromittierten Zustands darf nicht automatisch Vertrauen wiederherstellen.

## 5. Grenzen

- keine HA-/Failover-Garantie in 1.0.
- keine externe Objektspeicherpflicht.
- keine Kubernetes-Pflicht.
- konkrete RPO/RTO werden nicht zugesagt, bevor Betreiber und Backup-Verfahren sie getestet und festgelegt haben.
