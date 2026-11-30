# Code Signing Policy

## Windows (Ziel)

- Offizielle Releases sollen öffentlich vertrauenswürdig Authenticode-signiert sein.
- SHA-256 Signaturdigest und vertrauenswürdiger RFC-3161 Timestamp.
- Zu signierende Artefakte: Windows-Service, Tauri-GUI, Installer, Updater und ausgelieferte eigene ausführbare Hilfsprogramme, soweit Signierung für das Format sinnvoll ist.
- Produktionssignierung nur auf separatem isoliertem Runner / Signing-Dienst.
- keine Release-Schlüssel in gewöhnlichen GitHub Actions Secrets oder Repository.
- Signing Request nur für eindeutig identifizierte geprüfte Release-Artefakte.
- Signatur nach Signierung validieren.

## SignPath Foundation

Bevorzugtes kostenloses Ziel, sofern angenommen. Vorab schriftliche Prüfung der Eignung wegen RMM-, Vulnerability- und Network-Discovery-Funktionen. Bedingungen: <https://signpath.org/terms>. Microsoft Übersicht: <https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/code-signing-options>.

SignPath-Zertifikate werden auf SignPath Foundation ausgestellt; Publisher-Anzeige ist deshalb nicht der DaemonicaRMM-Projektname. Diese Tatsache und die Annahmeentscheidung müssen transparent kommuniziert werden.

## Übergang

Bis eine vertrauenswürdige Signierung verfügbar ist:
- Entwicklungszertifikat nur für lokale Tests.
- Release-Artefakte mit SHA-256 und Build-Metadaten.
- unsignierte öffentliche Builds explizit als unsigniert kennzeichnen.
- keine falsche Aussage über SmartScreen-Reputation.
- keine kostenpflichtige Alternative ohne neue Projektentscheidung.

## Linux

Paket-/Repositorysignatur mit Projekt-Schlüssel, dokumentierte Key Rotation und Prüfanleitung.

## macOS

Zurückgestellt; keine offizielle Notarisierung ohne geklärten kostenfreien Weg oder Finanzierung.
