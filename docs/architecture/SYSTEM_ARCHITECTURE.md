# System Architecture

## 1. Architekturziele

- Single-Server-Installation über Docker Compose als initialer Standard.
- Modularer Monolith als Backend-Architektur.
- Bis zu 10.000 Agents pro Installation als langfristiges Design-/Testziel.
- Kein HA-/Cluster- oder Kubernetes-Zwang.
- Lokale persistente Speicherung.
- Keine verpflichtende externe Cloud oder externe Objektablage.
- Spätere Auslagerung einzelner Komponenten ohne grundlegenden Produktneubau ermöglichen.

## 2. Technologieentscheidungen

| Schicht | Festlegung |
|---|---|
| Backend | Go, `net/http`, Chi v5 |
| Backend-Architektur | Modularer Monolith |
| Webfrontend | React + TypeScript + Vite, SPA |
| UI | shadcn/ui + Base UI, Tailwind CSS v4, eigenes Designsystem |
| Routing | TanStack Router |
| Server State | TanStack Query |
| UI State | Zustand |
| Formulare | React Hook Form + Zod |
| Datenbank | PostgreSQL |
| Datenbankzugriff | sqlc + pgx |
| Migrationen | Goose, SQL-first |
| Agents | Rust |
| Windows Agent UI | Tauri 2 + React/TypeScript |
| Agent-Nachrichten | Protocol Buffers |
| Agent-Transport | gRPC/HTTP2 primär; WebSocket-Fallback-Adapter |
| Browser-Echtzeit | REST + SSE + WebSockets |
| Remote Control | eigene WebRTC-basierte Engine, self-hosted relay |
| Job Queue | PostgreSQL-native, getrennte Jobdomänen |
| Deployment | Docker Compose, Ubuntu |

Versionsnummern von Bibliotheken werden beim Projektstart auf stabile, kompatible und kostenfreie Releases gepinnt und in Lockfiles fixiert. Diese Spezifikation friert keine konkreten Patch-Versionen ein.

## 3. Logische Komponenten

### Control Plane

- Webportal und API
- Identity & Access
- Tenant Management
- Device Management
- Policy Engine
- Job-/Command-Verwaltung
- Monitoring und Alerting
- Security Incident Management
- Notification und Reporting
- Integrations- und MCP-Eingang
- Audit

### Agent Plane

- Agent Gateway
- Enrollment und Geräteidentität
- Telemetrie und Events
- Command Delivery
- Agent Update Metadata
- Capability Registry

### Remote Control Plane

- Session Manager
- WebRTC Signaling
- TURN/Relay (zunächst eigene Infrastruktur)
- Browser Remote Client
- Agent Capture/Input Provider

### Data Plane

- PostgreSQL
- lokale persistente Dateispeicherung
- lokales Software-/Plugin-Repository
- Audit- und Incident-Evidence-Speicher

## 4. Kommunikationspfade

- Browser → Go API: HTTPS/REST.
- Browser ← Server-Liveevents: SSE.
- Browser ↔ interaktive Features: WebSocket, wo erforderlich.
- Agent ↔ Gateway: mTLS, gRPC über HTTP/2 primär; eigener WebSocket-Fallback mit demselben Protobuf-Nachrichtenmodell.
- Remote Browser ↔ Agent: WebRTC; Relay als Standardpfad.
- interne Module: synchrone Go-Interfaces und asynchrone Domain Events.
- Events: Transactional Outbox.

## 5. Datenhaltung

PostgreSQL ist die einzige verpflichtende Datenbank. Keine Pflicht für Redis, RabbitMQ, NATS, TimescaleDB oder S3/MinIO.

Lokales Dateisystem ist Standard für Pakete, Artefakte und Dateien. Eine Storage-Abstraktion darf spätere Provider ermöglichen, aber ein externer Speicher darf nicht nötig sein.

Monitoring-Zeitreihen werden mit nativer PostgreSQL-Partitionierung verwaltet. Retention und Aggregation sind konfigurierbar. Lasttests müssen die Grenzen der konkreten Hardware belegen.

## 6. Ausfallszenarien

- Agenten müssen bei Serververlust lokal definierte Daten puffern und mit Backoff/Jitter wiederverbinden.
- Nicht jeder Auftrag wird nach Wiederverbindung ausgeführt; Offline-Verhalten wird pro Auftragsklasse konfiguriert.
- Interaktive Remote-Sitzungen werden bei Verbindungsverlust beendet/verworfen.
- Background Jobs sind persistent, idempotent und lease-basiert.
- Regelmäßige Session-Erneuerung darf laufende, bereits ordnungsgemäß autorisierte Jobs nicht ständig unterbrechen.
- Sicherheitswiderruf, ausdrücklicher Jobabbruch und Incident-Containment müssen wirksam bleiben.

## 7. Skalierungsgrenze

10.000 Geräte sind Ziel für Architektur, Datenmodell und reproduzierbare Lasttests. Es ist kein Ziel, dieses Volumen auf jeder kleinen VPS zu betreiben. Gleichzeitige Remote-Sitzungen, Telemetrieintervalle, Sensoranzahl, Batch-Größe und Retention sind wesentliche Lastparameter.

## 8. Deploymentgrenze

Standard ist ein Host mit Docker Compose. Interne Module sind möglichst zustandsarm und klar abgegrenzt, aber keine unabhängige Microservice-Landschaft. Spätere Auslagerung von Gateway, TURN Relay oder Storage ist möglich. HA/Fusion/Cluster ist nicht Teil von 1.0.
