# Kommunikationsprotokolle

## 1. Agent ↔ Backend

- primär gRPC über HTTP/2 und mTLS.
- WebSocket-Fallback als eigener Transportadapter.
- beide Adapter verwenden dieselben Protocol-Buffer-Nachrichtenschemata bzw. dieselben versionierten logischen Messages.
- WebSocket ist nicht „gRPC über WebSocket“; Framing, Fehlerverhalten, Heartbeats und Backpressure sind explizit zu definieren.
- automatische Transportwahl: gRPC zuerst, bei dauerhaft nicht möglicher Verbindung kontrollierter Fallback.
- Reconnect mit Exponential Backoff und Jitter.
- Agent-Identität und Auftragsstatus bleiben transportunabhängig.

## 2. Browser ↔ Backend

- REST/HTTPS für reguläre Abfragen und Aktionen.
- OpenAPI ist der REST-Vertrag.
- SSE für serverseitige Liveupdates (mit Event-ID, Wiederaufnahme und autorisiertem Tenant Stream).
- WebSockets nur für bidirektionale interaktive Funktionen.
- Jeder Stream prüft Authentifizierung, Tenant, Ressourcenrechte und Widerruf.

## 3. Remote Control

- WebRTC-basierte Übertragung im Browser.
- selbst gehostete TURN/Relay-Infrastruktur als Ziel.
- Relay-only ist Standard.
- direkte P2P-Verbindung optional und nur nach MSP-Aktivierung; Netzwerk-/IP-Exposition und Fallback müssen transparent behandelt werden.
- kein externer Relay-Anbieter als Runtime-Abhängigkeit.
- Signalisierung ist an die autorisierte Session gebunden.
- Medien-/DataChannels verwenden WebRTC-Verschlüsselung; Relay darf Medieninhalte nicht unnötig entschlüsseln.

## 4. Protokollkompatibilität

- jede Agent-Protokollversion ist separat versioniert.
- Server unterstützt die aktuelle Agent-Hauptversion und mindestens die zwei vorherigen Minor-Versionen, sofern Protokollkompatibilität besteht.
- Sicherheitskritische Mindestversionen dürfen per Policy erhöht werden.
- inkompatible Agenten erhalten eine kontrollierte Fehlermeldung statt undefiniertem Verhalten.
- Protokollschemaänderungen müssen in CI gegen Kompatibilitätsregeln geprüft werden.

## 5. Datenübertragung

- reguläre Monitoring-Messwerte werden gebündelt übertragen.
- kritische Ereignisse werden priorisiert und unverzüglich übertragen.
- lokaler Puffer ist begrenzt; Retention und Overflow-Verhalten pro Eventklasse definieren.
- keine unkontrollierte Replay-Flut nach Wiederverbindung.
- Nachrichten besitzen ID, Timestamp, Tenant-/Device-Bezug aus verifiziertem Kontext und Idempotency-/Deduplication-Information.
