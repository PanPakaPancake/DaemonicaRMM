# API-Verträge und API-first-Entwicklung

## 1. Grundsatz

REST-Verträge werden vor Backend- und Frontendimplementierung definiert. OpenAPI ist die maßgebliche REST-Schnittstellendefinition. Nach D-03 (2026-12-06) gilt OpenAPI 3.1.0, bis die Generatoren 3.2 unterstützen; Generatorversionen sind gepinnt. Die verbindlichen Regeln stehen in `API_CONVENTIONS.md`.

## 2. REST

- versionierte Basis: `/api/v1/...`
- konsistente Fehlerstruktur mit maschinenlesbarem Code und korrelierter Request-ID
- Pagination, Sortierung und Filter klar spezifizieren
- Idempotency für kritische Create-/Command-Aktionen
- serverseitige Autorisierung für jede Operation
- keine Tenant-ID aus Clientdaten als Identitätsquelle
- generierte TypeScript Clients und Go-Interfaces/Serverstubs, wo geeignet
- generierte Artefakte und Generatorversion in CI reproduzierbar halten

## 3. Agent-Protokoll

Protocol Buffers bilden den versionierten Agent-Message-Vertrag. Protobuf- und REST-Verträge sind getrennt zu verwalten, aber über klare Domänenmodelle abgestimmt.

## 4. SSE und WebSockets

- SSE-Eventtypen und Payloads mit stabilen Schemas dokumentieren.
- WebSocket-Nachrichtentypen versionieren.
- Tenant- und Ressourcenautorisierung bei Connect und jeder relevanten Nachricht.
- keine direkte Verwendung von Browser-supplied tenant context.

## 5. Webhooks

- eingehend und ausgehend.
- HMAC-SHA-256 oder providergeeignete OAuth-/mTLS-Authentisierung.
- Timestamp, Event-ID, Replay-Schutz und Deduplizierung.
- signierte Payloads in festgelegtem, kanonischem Format.
- Retry und Dead Letter.
- Outgoing Webhooks schützen gegen SSRF, DNS Rebinding und Zugriff auf Loopback/Link-local/Private/Metadata-Ziele, außer explizit freigegebene Connectorfälle mit sicherem Allowlist-Mechanismus.
- Eingehende Webhooks dürfen ausschließlich registrierte, freigegebene Workflows/Actions auslösen.

## 6. OAuth

- OAuth 2.0 mit Service Accounts und Client Credentials für M2M.
- kurzlebige opaque Access Tokens.
- mindestens 256 Bit Zufallsentropie als Entwurfsziel; nur sicherer Hash wird gespeichert.
- persönliche API-Tokens sind benutzergebunden, scoped, zeitlich begrenzt und widerrufbar.
- `private_key_jwt` oder mTLS bevorzugen, Client Secret nur als Kompatibilitätsoption.
- konkrete Access-Token-Laufzeit noch zu entscheiden; kurzlebig und konfigurierbar.
- Scopes sind keine Ersatz-RBAC; Tenant- und Ressourcenrechte bleiben zusätzlich wirksam.

## 7. MCP

- optionaler MCP-Server, standardmäßig deaktiviert.
- Initialumfang: read-only-Abfragen plus eng begrenzte, freigegebene Aktionen (z. B. Ticket erstellen/approved Workflow starten).
- Streamable HTTP als bevorzugter Remote-Transport; ggf. lokale STDIO-Anbindung später.
- Authentisierung, Audience-Validierung und Tokenweitergabe gemäß aktueller MCP Authorization Specification.
- keine generischen Shell-, SQL- oder PowerShell-Tools.
- individuelle Client-Freigabe, Scopes, Rate Limits und Audit.
