# Workspace-Status

**Stand:** 2026-11-30 (Repository-Bestandsaufnahme vor Phase 0)

**Repository:** Öffentlich erstellt  
**GitHub:** PanPakaPancake/DaemonicaRMM  
**Repository-URL:** https://github.com/PanPakaPancake/DaemonicaRMM  
**Default Branch:** main  
**Branch-Schutz:** Pull Request erforderlich

**Dokumentation:** Initiales Projektpaket vollständig vorhanden. `LICENSE-INSTRUCTIONS.md` wurde nach Aufnahme der Lizenz entfernt (PR #4); veraltete Verweise darauf wurden bereinigt.

**Lizenz:** `LICENSE` enthält den vollständigen offiziellen Text der GNU AGPL v3 (661 Zeilen, 34.523 Byte). GitHub erkennt die Lizenz als AGPL-3.0.

**Manifest:** `FILE_MANIFEST.json` wurde neu erzeugt. Die bisherigen Werte (PR #1) stammten aus einer Windows-Arbeitskopie mit CRLF-Zeilenenden und passten deshalb nicht zum Repository-Inhalt (LF). Maßgeblich sind jetzt die Dateien, wie sie im Repository liegen (LF). `.gitattributes` erzwingt LF auch in Windows-Arbeitskopien, damit Hashes und Größen reproduzierbar bleiben. Das Manifest erfasst sich selbst nicht.

**Implementierung:** Phase 1 begonnen (2026-12-06). M1: Grundgerüst für Server (`server/`), Weboberfläche (`web/`), Rust-Workspace (`agent/`) und Produkt-CI (`.github/workflows/ci.yml`, `codeql.yml`); siehe `docs/product/PHASE1_PLAN.md`.

**Tests:** Keine Produkttests. PoC-Integrationstests für PoC A, B, C, C Ende-zu-Ende, PoC E, PoC G, PoC I und Lasttests PoC F vorhanden (nicht in CI). PoC D läuft als GitHub-Actions-Workflow auf einem Windows-Runner (`.github/workflows/poc-d-windows.yml`). PoC H läuft als Workflow auf Windows- und Linux-Runnern (`.github/workflows/poc-h-native-sandbox.yml`).

**Technische Machbarkeit:** Phase 0 läuft. PoC A (Tenant-Kontext/RLS) abgeschlossen, Ergebnis in `poc/a-tenant-context/README.md`, ADR-0022 freigegeben (Accepted, Auflagen für Phase 1). PoC C (PostgreSQL-Job- und Befehlswarteschlange, Datenbankteil) abgeschlossen, Ergebnis in `poc/c-job-queue/README.md`. PoC B (Agent-Kommunikation Go ↔ Rust, gRPC + WebSocket-Fallback, mTLS, Enrollment) abgeschlossen, Ergebnis in `poc/b-agent-comm/README.md`. PoC C Ende-zu-Ende (PostgreSQL-Befehlswarteschlange über gRPC/WebSocket bis zum Rust-Agent) abgeschlossen, Ergebnis in `poc/c-e2e/README.md`. PoC F (Lastmodell, Simulator, Messungen bis 10.000 simulierte Agents auf einem Einzelhost; kein Kapazitätsnachweis) erster Durchlauf, Ergebnis in `poc/f-load/README.md`. PoC D (Windows-Dienst, CNG-Schlüssel, Named Pipe) auf GitHub-Windows-Runner und physischem PC mit TPM 2.0 bestanden, Ergebnis in `poc/d-windows/README.md`. PoC E (WebRTC-Fernsteuerung im Browser, relay-only über eigenes TURN-Relay) abgeschlossen, Ergebnis in `poc/e-remote/README.md`. PoC G (Plugin-Sandbox, WASM/wasmtime im eingeschränkten Kindprozess) abgeschlossen, Ergebnis in `poc/g-plugin-sandbox/README.md`. Alle geplanten Phase-0-PoCs sind durchgeführt. Vorarbeit Phase 1: PoC I (TURN über TLS/443 vs. UDP unter schlechten Leitungen) abgeschlossen, Ergebnis in `poc/i-turn-latency/README.md` (nur lokal unter Linux als root ausführbar, nicht in CI). Kapazitätsmessung für die Referenz-VM (kompaktes Messwertformat, Verdichtung, Mandantentrennung) in `poc/f-load/README.md`, Abschnitt 9. PoC H (Prozess-Sandbox für native Plugins, Windows und Linux) abgeschlossen, Ergebnis in `poc/h-native-sandbox/README.md`; ADR-0023 am 2026-12-05 freigegeben (Accepted, Auflagen vor der Umsetzung).

**Offene Architekturentscheidungen:** Siehe OPEN_DECISIONS.md.

**Nächster Meilenstein:** Phase 0 – Technische Machbarkeit und Architekturvalidierung.

Dieses Dokument ist nach jedem abgeschlossenen Meilenstein zu aktualisieren.
