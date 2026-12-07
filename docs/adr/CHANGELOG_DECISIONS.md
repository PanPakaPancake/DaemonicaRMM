# Entscheidungsprotokoll – konsolidierter Stand

Dieses Dokument fasst den aktuellen Stand aus der Konzeptionsdiskussion zusammen. Es ist kein Ersatz für die einzelnen ADRs.

## Produkt und Betrieb

- Open Source, AGPL-3.0-only, kommerzielle MSP-Nutzung gestattet.
- Self-hosted, keine Hersteller-Cloud, keine verpflichtenden Paid Dependencies.
- Docker Compose auf einer Ubuntu-VM, lokale Datenhaltung, kein HA/Kubernetes in 1.0.
- Ziel 10.000 Agents pro Installation als Lasttest-/Architekturziel.

## Stack

- Go + Chi v5, modularer Monolith.
- React + TypeScript + Vite, shadcn/ui + Base UI + Tailwind CSS v4.
- TanStack Router, Query, Zustand, React Hook Form, Zod.
- PostgreSQL + RLS, sqlc + pgx, Goose.
- Rust Agents; Windows Tauri 2 UI.
- Protocol Buffers, gRPC/HTTP2 mit WebSocket-Fallback.
- REST + SSE + WebSockets im Portal.

## Daten/Queues

- PostgreSQL einzige Pflichtdatenbank und native Zeitreihenspeicherung.
- drei logische Jobdomänen: Outbox, interne Jobs, Agent Commands.
- Batch-Messwerte, kritische Events sofort/priorisiert.
- Monitoring lokal kritische Zustände erkennen, Server zentral Policy/Korrelation/Alert/Response.

## Sicherheit

- STRIDE, Attack Trees, ASVS 5.0.0 L2 + ausgewählte L3.
- feste Security Gates 0–6.
- kein externer Pentest als Pflicht vor 1.0.
- Tenant Context nicht vom Client, RLS + App AuthZ.
- interne PKI, 90 Tage Zertifikatsgültigkeit, Erneuerung Tag 60 Default.
- TPM bevorzugt, OS Key Store Fallback.
- TP Kennwort 15 Minuten / einmalige Nutzung als vorläufiger Standard.

## Produktfunktionen

- Windows Agent first; Linux frühe 1.x; macOS zurückgestellt.
- Browserbasierte eigene WebRTC Remote Control.
- Monitoring, Patch, Software Deployment, Assets, Security Incidents.
- Policy Engine + visueller Workflow Designer.
- Notification/Report Designer mit Widgets/Variablen/dynamischen SLA-/Tag-Regeln.
- SMTP + optional M365 Graph; ein- und ausgehende Webhooks.
- optionaler MCP Server, default disabled.
- lokale Plugins, Publisher-Signatur + lokale Freigabe, WASM Standard + isolierte native Runtime.
- CSV Migration und geführtes Offboarding.
- Backup Monitoring, aber keine eigene Backup Engine.
- mobile Apps später.

## Kosten/Signierung

- SignPath Foundation als kostenloses Windows-Signing-Ziel; Eligibility offen und wegen Security Tool Restrictions zu klären.
- macOS Signing/Notarization zurückgestellt, solange kein kostenloser Weg/Funding vorliegt.
- keine kostenpflichtigen Fallbacks ohne neue Entscheidung.

## Entscheidungen nach Phase 0 (2026-11-30, Timo)

- ADR-0022 (signierter, verbindungsgebundener Tenant-Kontext) freigegeben, mit Auflagen für Phase 1.
- R-027: Geräte ohne TPM erlaubt, im Portal sichtbar als „ohne TPM“ markiert; Mandant kann TPM verpflichtend machen.
- R-028: Fernsteuerung von UAC-Abfragen und Anmeldebildschirm nicht in 1.0; später nur als Option nach eigenem ADR.
- E-02 Messwerte: Rohwerte 48 h, 5-Minuten-Werte 30 Tage, Stundenwerte 13 Monate, kompaktes Format.
- E-03 Agent-Verbindung: Reverse Proxy nur als SNI/TCP-Passthrough, Agent-Gateway prüft mTLS selbst.
- E-04 Referenz-VM für Leistungsaussagen: 4 Kerne, 16 GB RAM, 500 GB SSD.
- E-05 SignPath-Antrag kurz vor dem ersten Release.
- E-06 Fernsteuerung: Zustimmung am Gerät standardmäßig an; unbeaufsichtigter Zugriff pro Mandant/Gerätegruppe einschaltbar.
- E-07 WebRTC im Rust-Agent: webrtc-rs, libwebrtc als Rückfall.
- E-08 Video-Codec: VP9 Standard, VP8 Rückfall, kein H.264.
- E-09 Relay: alles über Port 443 mit SNI-Weiterleitung (TURN über TLS).
- E-10 Native Plugins schon in 1.0; vorher eigener Sandbox-PoC (Windows/Linux) und ADR.
- E-11 WASM-Runtime: wasmtime im Agent/Collector, wazero im Go-Server.
- E-12 Kein Cache vorkompilierter Plugin-Module in 1.0.
- E-13 Jede Plugin-Version braucht Freigabe; Ein-Klick ohne neue Rechte; Automatik pro Plugin optional, standardmäßig aus.
- E-14 Datenbankzugang nur für Projektrollen; IDs bleiben in NOTIFY, nie Befehlsinhalt.

Details, Optionen und Begründungen: `docs/adr/PHASE0_DECISIONS.md`.

## Entscheidungen 2026-12-05 (Timo)

- ADR-0023 (Prozess-Sandbox für native Plugins, Windows LPAC + Job Object, Linux Landlock + seccomp) freigegeben, mit Auflagen vor der Umsetzung im Produkt. Restrisiken bleiben in R-005 offen.

## Entscheidungen 2026-12-07 (Timo)

- D-09 bis D-14 (Identity & Access vor M5) entschieden, jeweils Empfehlung übernommen: ein MSP je Installation, feste Rollen, Techniker nur für zugewiesene Kunden, wachsende Wartezeit und 15-Minuten-Sperre, Passwörter ab 15 Zeichen, Zurücksetzen nur über Admin. Details: `PHASE1_DECISIONS.md`.
- ADR-0024 (Identity, Anmeldung und Browser-Sitzungen) von Timo freigegeben (Accepted), ebenso die Lint-Ausnahme `api/vacuum-ignore.yaml` für Login und Ersteinrichtung. Die neuen Restrisiken R-032 bis R-034 bleiben offen (nicht akzeptiert).
- Nachtrag M5 Teil 2a zu ADR-0024 freigegeben (Accepted): Schlüsseldatei für Geheimnisse ist Pflicht, gemeinsamer Fehlversuchszähler für Passwort und zweiten Faktor, Step-up 15 Minuten für Änderungen an Faktoren, neues Sitzungstoken nach der MFA. Die Restrisiken R-035 und R-036 bleiben offen (nicht akzeptiert).
