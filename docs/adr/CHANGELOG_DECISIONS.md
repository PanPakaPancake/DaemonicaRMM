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
