# Projektstatus – DaemonicaRMM

- **Produktname:** DaemonicaRMM
- **Lizenzidentifier:** AGPL-3.0-only
- **Status:** Konzept / Spezifikationsphase
- **Repository:** Öffentlich auf GitHub angelegt
- **Repository-URL:** https://github.com/PanPakaPancake/DaemonicaRMM
- **Standardbranch:** main
- **Releaseziel:** Windows-first 1.0
- **Linux:** frühe 1.x-Ausbaustufe
- **macOS:** vorerst zurückgestellt
- **Langfristiges Skalierungsziel:** 10.000 Agents pro Installation

## Vorhanden

- Vollständige initiale Produktdokumentation
- Architekturentscheidungen (ADRs)
- Sicherheitskonzept und Security Gates
- Visueller Designleitfaden
- Marken- und Designreferenzen
- Zero-Cost-Policy
- Claude-Code-Arbeitsanweisungen
- Öffentliches GitHub-Repository
- Vollständige LICENSE-Datei (offizieller AGPL-3.0-Text, 661 Zeilen, von GitHub als AGPL-3.0 erkannt)
- GitHub Private Vulnerability Reporting aktiviert
- Geschützter main-Branch mit Pull-Request-Pflicht

## Noch nicht vorhanden

- Implementierter Backend-/Frontend-/Agent-Code
- Funktionsfähige CI/CD-Pipeline
- Verifizierte technische Machbarkeitsnachweise
- Überprüfte Hostinger-VPS-Konfiguration
- Finale Domain- und DNS-Konfiguration
- Bestätigte SignPath-Aufnahme

## Aktueller Entwicklungsstand

Repository-Bestandsaufnahme abgeschlossen (Stand 2026-11-30): Lizenz, Statusdokumente und `FILE_MANIFEST.json` wurden geprüft und korrigiert.

Phase 0 – Technische Machbarkeit und Architekturvalidierung läuft. PoC A (manipulationsresistenter Tenant-Kontext) ist abgeschlossen; der daraus abgeleitete ADR-0022 ist freigegeben (Accepted, mit Auflagen für Phase 1). PoC C (Job- und Befehlswarteschlange in PostgreSQL, Datenbankteil) und PoC B (Agent-Kommunikation Go ↔ Rust) sind abgeschlossen. PoC C Ende-zu-Ende (Befehle aus PostgreSQL über den Agent-Transport bis zum Rust-Agent) ist abgeschlossen. PoC F (Lastmodell und Simulator, Messungen mit bis zu 10.000 simulierten Agents auf einem Einzelhost) hat einen ersten Durchlauf; Ergebnis: Speicherbedarf der Messwerte ist der erste Engpass. Das ist kein Kapazitätsnachweis. PoC D (Windows-Dienst mit nicht exportierbarem CNG-Schlüssel, Named Pipe) ist abgeschlossen: auf einem GitHub-Windows-Runner und auf einem physischen PC mit TPM 2.0 nachgewiesen. PoC E (browserbasierte Fernsteuerung über WebRTC, ausschließlich über ein selbst gehostetes TURN-Relay) ist abgeschlossen: 1080p-Bild und Eingabekanal im Browser nachgewiesen, Relay blockiert interne Ziele; die Fernsteuerung von UAC/Anmeldebildschirm braucht ein eigenes ADR und kommt nicht in 1.0 (R-028, entschieden). PoC G (Plugin-Sandbox: WASM mit wasmtime im eingeschränkten Kindprozess, Signatur und lokale Freigabe) ist abgeschlossen; die Windows-Prozess-Sandbox ist nur als Studie beschrieben. Vorarbeit Phase 1: PoC H (Prozess-Sandbox für native Plugins, Windows und Linux) ist abgeschlossen; ADR-0023 ist freigegeben (Accepted, 2026-12-05, mit Auflagen vor der Umsetzung). PoC I (Fernsteuerung über TURN auf TLS/443 im Vergleich zu UDP, mit simulierten schlechten Leitungen) ist abgeschlossen: Bei guter Leitung gleichwertig, ab etwa 1 % Paketverlust ist TLS/443 deutlich schlechter, ab 3 % nicht mehr bedienbar; TLS/443 taugt als Rückfallweg, nicht als Standardweg. Kapazitätsmessung für die Referenz-VM (kompaktes Messwertformat nach E-02) durchgeführt: Normalbetrieb mit 10.000 Geräten braucht ≈ 0,3 Kerne und ≈ 92 GB Plattenplatz für Messwerte; das ist noch kein Kapazitätsnachweis (Bestätigung auf echter VM offen).

Dieses Repository enthält die verbindliche Konzeptions- und Spezifikationsgrundlage des Projekts.
