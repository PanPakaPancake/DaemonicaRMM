# Zero-Cost & Self-Hosted First Policy

**Status: verbindliche Produktvorgabe.** DaemonicaRMM ist ein Open-Source-Projekt ohne geplante Einnahmen; freiwillige Spenden können später unterstützen, dürfen aber niemals Voraussetzung für Kernfunktionen, Updates oder Nutzung sein.

## 1. Verbotene Pflichtabhängigkeiten

Nicht zulässig als Voraussetzung für regulären Produktbetrieb:
- kostenpflichtige Runtime-Bibliotheken oder Framework-Lizenzen
- verpflichtende SaaS-Dienste oder Hersteller-Clouds
- kostenpflichtige API-Abonnements
- Dienst-/Nutzer-/Gerätelimits, die später zwingend Zahlung erfordern
- kostenpflichtige Managed Datenbanken, Object Storage, Queues oder Relay-Dienste
- Paywalls für Kernfunktionen
- proprietäre Laufzeitkomponenten, die den Self-Hosted-Betrieb verhindern

## 2. Dependencies

Vor jeder direkten/transitiven Dependency:
- Lizenz identifizieren und mit `AGPL-3.0-only`-Projektkomposition bewerten.
- Preis-/Nutzungsmodell und Limits prüfen.
- prüfen, ob der reguläre Betrieb offline/self-hosted möglich ist.
- Telemetrie, CDN und Call-home prüfen.
- transitive und optionale Pakete, Build Tools, Fonts, Icons, Dokumentationsassets und Binaries berücksichtigen.
- Ergebnis in SBOM/Third-Party Notices.

„Kostenloser Tarif“ ist kein ausreichender Nachweis, wenn die Funktion bei Wachstum kostenpflichtig wird oder zentrale Nutzungslimits besitzt.

## 3. Erlaubte optionale Provider

Kunden können eigene kostenpflichtige Dienste verwenden, wenn diese ihre eigenen Verträge/Lizenzen besitzen (z. B. vorhandener M365-Tenant, SMTP-Provider oder PSA-System). DaemonicaRMM darf diese Dienste nicht voraussetzen. Es muss einen kostenfreien/self-hosted Basispfad geben.

## 4. Infrastruktur

Initial verfügbar: GitHub, eigene Domain/DNS und vorhandene Hostinger VPS. Docker Compose auf Ubuntu; PostgreSQL lokal; lokale Paketspeicherung; Let's Encrypt für TLS. Konkrete VPS-Ressourcen und laufende Hostingkosten sind nicht als kostenlos zu behaupten.

GitHub Actions Nutzung muss die zum Zeitpunkt des Projektbetriebs gültigen kostenlosen Konditionen berücksichtigen. Kritische Releases sollen auf isolierten eigenen Runnern baubar bleiben. Änderungen der GitHub-Free-Tier-Regeln sind zu beobachten; Buildbarkeit darf nicht an ein kostenpflichtiges Tier gebunden sein.

## 5. Signierung

### Windows

- Ziel: öffentlich vertrauenswürdige Authenticode-Signierung offizieller Releases.
- bevorzugter kostenfreier Weg: SignPath Foundation, vorbehaltlich formaler Annahme.
- SignPath verlangt OSI-approved OSS, aktiv gepflegtes und bereits veröffentlichtes Projekt, nachvollziehbaren Build und weitere Prozessregeln.
- SignPath Foundation schließt „hacking tools“ aus, darunter bestimmte aktive Security-Diagnose-/Vulnerability-Scanner. DaemonicaRMM umfasst Vulnerability- und Network-Management-Funktionen. **Vor Bewerbung schriftlich klären, ob das Gesamtprojekt oder eine sachlich abgegrenzte Agent-Komponente signierbar ist. Keine Funktionen verschleiern, um Bedingungen zu umgehen.**
- Wenn keine kostenfreie Signierung verfügbar ist: keine kostenpflichtige Signierung automatisch anschaffen. Release-Optionen (unsigned mit transparentem Hinweis, MSIX/Store-Pfad, Verschiebung des stabilen Windows-Distributionswegs) müssen bewusst entschieden werden.
- Checksums/Provenance sind kein Ersatz für Publisher-Signaturen.

### macOS

macOS-Agent und offizielle Notarisierung zurückgestellt, bis ein kostenloser, zulässiger Weg oder Finanzierung existiert. Kein Pflichtkauf eines Apple Developer Program in 1.0.

### Linux

Eigene freie Paket-/Repository-Verifikations- und Signaturverfahren; keine kostenpflichtige CA erforderlich.

## 6. Spenden

Freiwillige Spenden (z. B. später über eine geeignete Plattform) dürfen Infrastruktur, Signierung, Testhardware oder Security Review unterstützen. Keine bezahlten Produktfunktionen.

## 7. Entscheidungsregel

Wenn eine neue Funktion nicht ohne kostenpflichtigen Anbieter sinnvoll bereitgestellt werden kann, ist sie optionaler Connector oder wird verschoben. Claude darf nicht stillschweigend eine bezahlte Abhängigkeit einbauen.
