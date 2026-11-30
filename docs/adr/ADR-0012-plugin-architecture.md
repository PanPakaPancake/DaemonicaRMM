# ADR-0012: Plugin- und Sensorarchitektur

- Status: Accepted direction; Sandbox-POCs offen.

## Entscheidung
Skriptbasierte Sensoren plus natives SDK. Lokales Plugin-Repository in 1.0; Community Marketplace später. Publisher-Signatur plus lokale Freigabe. WASM als Standard, native Plugins in isolierten Prozessen. Drei Ziele: Endpoint, Server, Network Collector.

## Konsequenzen
- keine Plugins im privilegierten Agent-/Backend-Prozess.
- Default-deny Capabilities und Ressourcenlimits.
- konkrete WASM Runtime und OS Sandboxes via POC.
- Plugin Signatur bedeutet nicht Unbedenklichkeit; lokale Freigabe bleibt nötig.
