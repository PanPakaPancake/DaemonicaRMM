# ADR-0008: Agent- und Browserkommunikation

- Status: Accepted; konkrete Bibliotheks-/Protocol-Versionen werden beim Start gepinnt.

## Entscheidung
Agent: gRPC/HTTP2 primär, WebSocket-Fallback über eigenen Transportadapter, gemeinsames Protobuf-Nachrichtenmodell. Browser: REST, SSE für Einweg-Liveupdates, WebSockets für bidirektionale Interaktion.

## Konsequenzen
- Transportadapter dürfen Autorisierung, Sequenzierung, Message IDs und Jobsemantik nicht duplizieren.
- WebSocket-Fallback ist kein gRPC-Web.
- Reconnect mit Backoff/Jitter.
- Contract Tests über beide Agent-Transporte.
