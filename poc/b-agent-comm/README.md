# PoC B – Agent-Kommunikation Go ↔ Rust (gRPC/HTTP2 + WebSocket-Fallback)

**Status:** abgeschlossen für den geplanten Umfang. Persistente Befehle über diesen Transport: siehe `../c-e2e/README.md` (PoC C Ende-zu-Ende).
**Bezug:** ADR-0008 (Accepted), R-002, R-020, COMMUNICATION_PROTOCOLS.md, SECURITY_BASELINE.md Abschnitt 4.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

ADR-0008 legt gRPC über HTTP/2 als primären Agent-Transport fest und einen eigenen WebSocket-Adapter als Fallback, beide mit demselben Protobuf-Nachrichtenmodell. Offen war, ob ein Go-Server und ein Rust-Agent damit zuverlässig zusammenarbeiten: mit mTLS-Geräteidentität, Enrollment, Wiederverbindung nach Netzstörungen und ohne dass die beiden Transporte unterschiedliche Semantik entwickeln (R-020).

## 2. Aufbau

```
Rust-Testagent ──gRPC/HTTP2 + mTLS──► TCP-Proxy (Passthrough, Störungen) ──► Go: gRPC-Adapter ─┐
              └─WebSocket + mTLS────► TCP-Proxy (Passthrough, Störungen) ──► Go: WS-Adapter ───┴► Hub (eine Sitzungslogik)
```

- **Vertrag:** `proto/daemonica/agent/v1/agent.proto`. Der WebSocket-Adapter überträgt je Binary-Frame genau eine `AgentMessage`/`ServerMessage`. Er ist kein gRPC-Web und kein gRPC über WebSocket.
- **Hub** (`server/gateway/hub.go`): Hello/Welcome, Protokollversion, Heartbeat-Überwachung, Befehlszustellung, Ergebnis, Ack, Widerruf. Existiert genau einmal; die Adapter reichen nur Nachrichten durch. Befehle kommen aus einem austauschbaren `Store` (`server/gateway/store.go`): hier `MemStore` im Speicher, in PoC C Ende-zu-Ende der PostgreSQL-Store.
- **Identität:** Mandant und Gerät stehen als URI-SAN `urn:daemonica:device:<tenant>:<device>` im Gerätezertifikat. Der Server liest sie ausschließlich aus dem durch TLS verifizierten Zertifikat. Angaben des Agents in `Hello` werden ignoriert.
- **Enrollment:** Einmal-Token (nur als SHA-256 gespeichert) → Agent erzeugt ECDSA-P-256-Schlüssel lokal und schickt nur einen CSR → Server stellt ein 90-Tage-Zertifikat aus und vergibt die Geräte-ID. Über gRPC und, falls HTTP/2 blockiert ist, über WebSocket.
- **Widerruf:** Seriennummernliste; widerrufene Zertifikate werden beim TLS-Handshake abgewiesen, laufende Sitzungen sofort beendet.
- **Agent** (`agent/src/main.rs`): Backoff exponentiell mit Full Jitter; im Modus `auto` nach 3 gescheiterten gRPC-Versuchen Wechsel auf WebSocket und regelmäßige Rückkehrversuche zu gRPC. Ausgeführte Befehls-IDs werden **vor** der Rückmeldung persistiert; bei erneuter Zustellung wird nur das gespeicherte Ergebnis erneut gemeldet. Unbestätigte Ergebnisse meldet der Agent nach jedem Verbindungsaufbau erneut. Abgelaufene Befehle führt er nicht aus (zweite Schutzschicht; hängt von der Geräteuhr ab).
- **TLS:** nur TLS 1.3. Proxy im Test ist reines TCP-Passthrough, so wie ein Reverse Proxy im TLS-Passthrough-Modus.

## 3. Technologien und Abhängigkeiten

| Seite | Komponente | Version | Lizenz |
| --- | --- | --- | --- |
| Go | google.golang.org/grpc | v1.85.0 | Apache-2.0 |
| Go | google.golang.org/protobuf | v1.36.12 | BSD-3-Clause |
| Go | github.com/coder/websocket | v1.8.15 | ISC |
| Go | golang.org/x/net, x/sys, x/text; genproto | siehe `server/go.mod` | BSD-3-Clause / Apache-2.0 |
| Rust | tonic, tonic-prost, prost | 0.14.x | MIT |
| Rust | tokio-tungstenite | 0.30.x | MIT |
| Rust | rustls (Crypto-Provider ring) | 0.23.x | Apache-2.0 / ISC / MIT |
| Rust | rcgen, pem, rand, serde_json, tokio | siehe `agent/Cargo.lock` | MIT / Apache-2.0 |
| Build | buf v1.75.0, protoc-gen-go v1.36.12, protoc-gen-go-grpc v1.6.2 | nur Codegenerierung | Apache-2.0 / BSD-3-Clause |
| Build | protox 0.9 (Rust, ersetzt protoc), tonic-prost-build | nur Build | MIT / Apache-2.0 |

Rust-Abhängigkeitsgraph insgesamt: 187 Crates, ausschließlich permissive Lizenzen (MIT, Apache-2.0, BSD, ISC, Zlib, Unicode-3.0), keine ohne Lizenzangabe. Alle mit AGPL-3.0-only kompatibel. Keine kostenpflichtigen Dienste; Buf läuft nur lokal (keine Buf-Registry, kein Konto).

## 4. Ausführen

**Voraussetzungen:** Go ≥ 1.24 und Rust (stable). Unter Windows braucht der Rust-Crypto-Provider `ring` die „Build Tools for Visual Studio“ (C-Compiler). Es wird keine Datenbank und kein Docker benötigt.

In PowerShell im Ordner `poc/b-agent-comm/server`:

```powershell
go test -count=1 -v ./...
```

Der Test baut den Rust-Agent automatisch (`cargo build` in `../agent`) und startet ihn als echten Prozess. Laufzeit ca. 30 Sekunden.

Go-Code neu generieren (nur nach Änderungen an der `.proto`-Datei), im Ordner `poc/b-agent-comm`:

```powershell
go install github.com/bufbuild/buf/cmd/buf@v1.75.0
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
buf lint
buf generate
```

## 5. Ergebnisse (2026-11-30)

Umgebung: Linux-Cloud-Container, Go 1.26.0, Rust 1.97.0. Zwei vollständige Läufe, beide grün.

| Test | Prüft | gRPC | WebSocket |
| --- | --- | --- | --- |
| `TestContract/…/identity comes from certificate` | Server nutzt Geräte-ID aus dem Zertifikat; gefälschte ID im Hello wirkt nicht | PASS | PASS |
| `TestContract/…/command delivered` | Befehl → Ausführung → Ergebnis → Ack, genau 1 Zustellung | PASS | PASS |
| `TestContract/…/heartbeats` | Leerlaufsitzung bleibt über > 3 Heartbeat-Intervalle stabil | PASS | PASS |
| `TestContract/…/lost ack` | Rückmeldung geht verloren, Verbindung bricht ab → erneute Zustellung, Agent führt **nicht** erneut aus | PASS | PASS |
| `TestContract/…/expired command` | Abgelaufener Befehl wird vom Agent abgelehnt, nicht ausgeführt, Ergebnis bestätigt (ergänzt mit PoC C Ende-zu-Ende) | PASS | PASS |
| `TestContract/…/incompatible protocol` | Agent mit Protokoll 2.x wird kontrolliert abgewiesen, beendet sich | PASS | PASS |
| `TestReconnectAfterOutage` | 10 s Ausfall (Verbindungen gekappt, neue abgewiesen); Backoff 100 → 1.600 ms mit Jitter; danach Wiederverbindung, während des Ausfalls eingestellter Befehl genau einmal ausgeführt | PASS | PASS |
| `TestFallbackToWebSocketAndBackToGRPC` | gRPC-Port gesperrt: Enrollment und Sitzung über WebSocket; nach Freigabe Rückkehr zu gRPC; Befehle über beide | PASS (transportübergreifend) | |
| `TestUnauthenticatedClientsAreRejected` | ohne Client-Zertifikat, mit Zertifikat einer fremden CA, mit widerrufenem Zertifikat (laufende Sitzung endet sofort, Neuverbindung abgewiesen) | PASS | PASS |
| `TestEnrollmentTokens` | Token nur einmal nutzbar; abgelaufenes Token abgewiesen; Server vergibt Identität, 90 Tage Gültigkeit | PASS | PASS |

**Gemessener Backoff** (Beispiel aus einem Lauf): Obergrenzen 100, 200, 400, 800, 1.600, 1.600 … ms; tatsächliche Wartezeiten zufällig darunter (z. B. 34, 13, 118, 671, 1.213, 1.359, 127 …). Damit verbinden sich viele Agents nach einem Serverausfall nicht gleichzeitig neu.

**Mutationstest:** Widerrufsprüfung in Handshake und Hub entfernt → der Widerrufstest schlägt fehl.

## 6. Befunde während des PoC

1. **Interop gRPC Go ↔ tonic:** Der Rust-Client (tonic) wartet beim Öffnen eines bidirektionalen Streams auf die Antwort-Header, der Go-Server sendet sie standardmäßig erst mit der ersten Nachricht. Folge: Hänger bis zum Timeout. Lösung: Server sendet die Header sofort (`stream.SendHeader`). Diese Regel gehört in die Gateway-Implementierung und in die Contract-Tests.
2. **Rust-Namenskollision:** Eine RPC namens `Connect` kollidiert mit dem generierten Konstruktor `connect()` des tonic-Clients. Die RPC heißt deshalb `Session`.
3. **Reverse Proxy (Risiko 3 aus dem Plan):** Im Test funktioniert mTLS durch einen reinen TCP-Passthrough-Proxy ohne Weiteres. Ein TLS-terminierender Proxy würde die Zertifikatsidentität verlieren. Empfehlung für Phase 1: Agent-Gateway terminiert TLS selbst; der Reverse Proxy leitet die Agent-Ports per SNI/TCP-Passthrough weiter.

## 7. Grenzen und offene Fragen

- **Befehle liegen im Speicher.** Die Kopplung an die PostgreSQL-Queue aus PoC C (inkl. Ablauf, `unknown`, Mandantenkontext beim Zustellen) ist der nächste Schritt („PoC C Ende-zu-Ende“).
- **Schlüssel liegen als Datei** im State-Ordner. TPM/CNG und eine geschützte Ablage sind Gegenstand von PoC D; ebenso die manipulationsgeschützte, begrenzte Liste ausgeführter Befehle.
- **CA vereinfacht:** eine einzige In-Memory-CA. Offline-Root, Intermediate, Key Ceremony, Zertifikatserneuerung an Tag 60 und CRL/OCSP-Verteilung sind nicht untersucht (R-007).
- **Widerrufsliste** liegt im Speicher des Gateways; bei mehreren Gateway-Instanzen muss sie geteilt werden.
- **Kein TLS-terminierender Proxy getestet**, kein Test über echtes WAN, keine HTTP/2-blockierende Middlebox (simuliert durch gesperrten Port).
- **Backpressure:** Bei vollem Sendepuffer (256 Nachrichten) wird die Sitzung beendet; Last- und Flusskontrolle sind Teil von PoC F.
- **Enrollment-Missbrauch** (Rate Limiting, Token-Bindung an Gerätemerkmale) nicht untersucht.
- **Protokoll-Minor-Versionen** und die Regel „aktuelle + zwei vorherige Minor-Versionen“ sind nur vorbereitet, nicht getestet.
- **Nicht ausgeführt (`NOT RUN`):** govulncheck, cargo-audit, staticcheck, Secret-Scanner, Test unter Windows. Ausgeführt: `go vet`, `gofmt`, `buf lint`, `cargo build` und `cargo clippy` ohne Warnungen, `cargo fmt`.
