# Browserbasierte Remote Control

## 1. Produktanforderung

Fernwartung wird vollständig im Browser des Technikers ausgeführt. Eine separate Techniker-Desktopanwendung ist nicht Voraussetzung. Die Technik dahinter ist austauschbar, solange Sicherheit, Performance, Zuverlässigkeit und Self-Hosting erfüllt sind.

## 2. Beschlossene Richtung

- eigene Remote-Control-Engine
- Rust-Agent-Komponenten und native OS-Capture/Input-Provider
- WebRTC-basierte Medien-/Datenübertragung als Ausgangspunkt
- Go Session Manager und Signalisierung
- selbst gehostete Relay-/TURN-Infrastruktur
- Browser-Remote-Client
- Relay-only als Standard
- optional direkte P2P-Verbindung nur wenn MSP sie ausdrücklich aktiviert und Datenschutz-/IP-Exposition transparent ist
- keine Fremd-Relay-Cloud als Pflicht

## 3. Funktionsumfang 1.0

- Bildschirmübertragung
- Maus-/Tastatursteuerung
- Mehrmonitor-Unterstützung
- Zwischenablage
- Benutzerzustimmung gemäß Policy
- unbeaufsichtigte Sitzung nur gemäß expliziter Kundenrichtlinie
- Sitzungsstatus und Verbindungsqualität
- zentrale Sitzungsbeendigung
- vollständige Auditierung der Session-Metadaten

Dateiübertragung, Audio, Aufzeichnung, erweiterte Mehrbenutzersitzungen und mobile Clients sind spätere Erweiterungen.

## 4. Sicherheitsanforderungen

- Techniker- und Ressourcenberechtigung vor Session Start.
- Session Tokens kurzlebig, zweckgebunden und einmalig/eng begrenzt.
- Signalisierung gegen Session Hijacking absichern.
- Medienverschlüsselung zwischen Endpunkten; Relay soll nicht als Klartext-Endpunkt fungieren.
- Benutzereinwilligung oder Unattended-Policy nachvollziehbar dokumentieren.
- UAC/Secure Desktop, macOS TCC und Linux Desktop Permissions nicht umgehen.
- Bei fehlenden Berechtigungen klare Hinweise statt stiller Umgehung.
- Sitzungen sichtbar und zentral beendbar.
- Kein beliebiges Remote-Shell- oder Datei-Zugriffsrecht aus der reinen Bildschirmfreigabe ableiten.

## 5. Performance- und Machbarkeitsnachweis

Vor produktiver Freigabe muss ein POC auf echter Hardware/Browsern verschiedene Codec-, Auflösungs-, Bildraten- und Netzwerkszenarien prüfen. Metriken: End-to-end-Latenz, Frame Rate, Qualität, CPU/RAM, Bitrate, TURN-Durchsatz, gleichzeitige Sessions, Packet Loss und Wiederverbindung.

Die Relay-Hardware ist nach gleichzeitigen Sessions und Bandbreite zu dimensionieren, nicht nur nach registrierten Agenten. Der vorhandene VPS ist nur Pilot-/Entwicklungsumgebung, bis Lasttests etwas anderes belegen.

## 6. Offene Punkte

- konkrete WebRTC-Stack-/Codec-/Capture-Bibliotheken
- Browser-Kompatibilitätsmatrix
- UAC/Secure Desktop Machbarkeit
- Firewall-/NAT-Fallbacks
- TURN Deployment und Ressourcenlimits
- genaue P2P-Einstellung und Datenschutzoberfläche
