# Agent-Architektur und Plattformstrategie

## 1. Gemeinsames Modell

- Agenten sind Rust-basiert.
- Jede Plattform implementiert native Provider für Systemfunktionen.
- Der Server erhält Capability-Metadaten und entscheidet anhand von Plattform, Agent-Version, Richtlinie und RBAC, welche Funktionen angeboten werden.
- Capability-Meldungen erteilen selbst keine Berechtigung.
- Alle Agenten verwenden ein gemeinsames, versioniertes Nachrichtenmodell.

## 2. Windows (Primärplattform 1.0)

### Prozesse

- privilegierter Rust-Windows-Service für Agent-Kommunikation, Monitoring, Inventar, Aufgaben, Update und Sicherheitsfunktionen.
- separate Tauri-2-GUI im angemeldeten Benutzerkontext.
- abgesicherte IPC, z. B. Named Pipes mit Authentifizierung, ACLs und Message Authorization.
- GUI ist nicht SYSTEM und darf keine implizite Privilegienausweitung erhalten.

### GUI-Modi

- Endanwender-Modus: Status, Supportanfrage, Benachrichtigungen, Zustimmung zu Remote-Sitzung und Wartungsinformationen.
- Administrationsmodus: erweiterte Diagnose/Settings mit lokaler Authentisierung und serverseitiger Berechtigung; keine alleinige Vertrauenserteilung durch GUI.

### Tamper Protection

- strenger Basisschutz.
- legitime Deaktivierung über Portal oder lokaler Adminmodus/CLI mit Geräte-bezogenem, rotierendem TP-Kennwort.
- vorläufiges Modell: 15 Minuten Gültigkeit, einmalige Verwendung.
- keine dauerhaften/globalen TP-Passwörter.
- Deinstallationsfreigabe getrennt von allgemeiner Wartungsfreigabe.
- CLI-Kennwort nicht als sichtbarer Prozessparameter.
- Offline-Recovery-Design vor Implementierung spezifizieren.
- Schutz wird nach Ablauf/Freigabe automatisch wiederhergestellt.
- realistisches Threat Model: lokaler Administrator/SYSTEM/Kernel kann Schutzmechanismen kompromittieren; keine absolute Manipulationssicherheit behaupten.

### Schlüssel

- TPM 2.0 bevorzugt, nicht exportierbar.
- Fallback über abgesicherten Windows CNG Key Store mit restriktiven ACLs.
- Gerätezertifikat und Schlüsselspeicherstatus sichtbar machen.

### Zielplattformen

- x64 vollständig.
- ARM64 architektonisch berücksichtigen und möglichst früh nativ unterstützen.
- x86 nicht vorgesehen.
- Server Core ohne GUI mit vollem Service-Betrieb.
- Desktop Experience zusätzlich mit Tauri-GUI.

## 3. Linux (frühe 1.x-Ausbaustufe)

- Headless Rust-Service als systemd-Service.
- separater Diagnose-CLI.
- Ubuntu LTS und Debian Stable zuerst.
- x86_64 vollständig; ARM64 möglichst früh nativ.
- `.deb`-Pakete initial; RHEL-Familie und RPM später.
- minimale Root-Rechte, gehärtete systemd-Unit, getrennte Benutzer-/Dateirechte.
- TPM/Secure Element nur verwenden, sofern verfügbar und sinnvoll; Fallback-Mechanismen transparent dokumentieren.

## 4. macOS (zurückgestellt)

Geplantes Modell:
- Rust LaunchDaemon.
- optionaler Tauri-2-User-Companion in Benutzersitzungen.
- Apple Silicon ARM64 primär; Intel x86_64 eingeschränkte Legacy-Kompatibilität.
- signiertes/notarisiertes PKG, manuelle und stille Installation, MDM-Konfigurationen.

Aufgrund der Zero-Cost-Vorgabe wird macOS nicht Release-blockierend für 1.0. Implementierung und öffentliche Verteilung werden erst eingeplant, wenn eine zulässige kostenfreie Signierungs-/Notarisierungsmöglichkeit oder Finanzierung vorliegt. Apple TCC und andere Plattformschutzmechanismen werden nicht umgangen.

## 5. Capability-Modell

Jede Capability hat mindestens:
- stabile ID und Version
- Plattform / Architektur
- Status: verfügbar, eingeschränkt, fehlende Berechtigung, nicht unterstützt
- Voraussetzungen und erforderliche Betriebssystemberechtigungen
- minimale Agent-/Protokollversion
- Einschränkungen und Diagnosehinweis

Capability ist eine technische Aussage, kein Autorisierungsnachweis.
