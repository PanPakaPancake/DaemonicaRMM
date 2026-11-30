# ADR-0010: Eigene browserbasierte Remote Control

- Status: Richtung Accepted; POC vor vollständiger Implementierung verpflichtend.

## Entscheidung
Eigene Remote-Control-Engine; Browser als Technikeroberfläche; Rust Agent Capture/Input; WebRTC als technologische Ausgangsbasis; Go Session Manager/Signaling; selbst gehosteter TURN/Relay. Relay-only Standard, optional direkter P2P-Modus nach MSP-Freigabe.

## Konsequenzen
- keine separate Techniker-App.
- sichere Session AuthZ, consent/unattended policy und Audit.
- WebRTC/Relay Performance, Browserunterstützung, Windows Secure Desktop und Betriebssystemrechte müssen POC bestehen.
- keine Drittanbieter-Relay-Cloud.
