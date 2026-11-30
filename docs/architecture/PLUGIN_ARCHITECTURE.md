# Plugin- und Sensorarchitektur

## 1. Zwei Erweiterungsebenen

- Skriptbasierte Custom Sensoren für Techniker (PowerShell auf Windows; Bash/Python-Provider später und optional).
- dokumentiertes natives Sensor-SDK für Entwickler.

Sensorergebnisse werden als strukturierte Metrics, Status oder Events zurückgegeben. Skripte und Plugins werden nicht ungeprüft im privilegierten Agent-Prozess ausgeführt.

## 2. Vertrauensmodell

Jedes installierbare Plugin benötigt:
1. gültige Herausgebersignatur / Integritätsprüfung
2. lokale explizite Freigabe durch die jeweilige DaemonicaRMM-Installation
3. Manifest- und Capability-Prüfung
4. dokumentiertes Ausführungsziel und Berechtigungsmodell

Signatur bestätigt Herkunft/Integrität, nicht Unbedenklichkeit. Lokale Freigabe bleibt zusätzlich erforderlich.

## 3. Runtime

- WASM ist Standard für portable Erweiterungen.
- Native Plugins nur als kontrollierte Ausnahme in separaten, abgesicherten Prozessen.
- native Plugins niemals im privilegierten Agent- oder Backend-Prozess laden.
- Ressourcen-, Laufzeit- und Berechtigungsgrenzen.
- abgesicherte IPC.
- Plugin-Crash darf Agent/Backend nicht beenden.

## 4. Ausführungsziele

Drei getrennte Ziele mit unterschiedlichen Capabilities und Rechteprofilen:

- Endpoint: Sensoren und lokale Geräteintegration.
- Server: Datenprovider und Backend-Erweiterung.
- Network Collector: SNMP-/Netzwerkerfassung in autorisierten Netzen.

Ein Plugin darf nicht automatisch zwischen Ausführungszielen wechseln.

## 5. Repository

1.0: lokales Plugin-Repository mit Upload, Versionierung, Signatur, Freigabe, Kompatibilität, Rollback/Deinstallation und Audit.  
Später: öffentlicher Community Marketplace, optional und niemals Pflicht.

## 6. Sicherheitsdetails vor Implementierung

- WASM-Runtime und konkrete Sandbox-Berechtigungen durch POC bewerten.
- Native Prozess-Sandbox je OS festlegen.
- Dateisystem-/Netzwerkzugriff default-deny.
- Plugin-Signing-Key-Vertrauen, Rotation und Revocation designen.
- SBOM und Lizenzprüfung transitiver Plugin-Abhängigkeiten.
- sichere Update- und Downgrade-Policy.
