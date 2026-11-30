# PoC E – Fernsteuerung im Browser über eigenen Relay (Studie und Spike)

**Status:** Spike abgeschlossen. Die Windows-Teile (Bildschirmaufnahme, Encoder, Eingaben, UAC) sind nur als Studie beschrieben, nicht umgesetzt.
**Bezug:** CLAUDE.md Abschnitt 7, R-004, R-023, ADR zur WebRTC-Richtung (siehe ADR_INDEX), SECURITY_BASELINE.md.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

Beschlossen ist:
- Fernsteuerung im Browser, ohne Techniker-App;
- eine eigene WebRTC-basierte Engine;
- ein selbst gehosteter Relay;
- **Relay-only als Standard**.

Offen war:
- ob ein Browser mit einem Agent nur über einen eigenen TURN-Relay ein Bild in Bildschirmauflösung flüssig bekommt;
- wie die Zugangsdaten zum Relay abgesichert werden;
- ob der Relay als Sprungbrett ins interne Netz missbraucht werden kann;
- was ein Relay pro Sitzung kostet.

## 2. Aufbau

```
Browser (Chromium, Techniker) ──WebRTC, nur Relay-Kandidaten──► TURN-Relay (pion/turn, eigener Server)
                                                                  │
Agent (pion/webrtc, Gerät)   ──WebRTC, nur Relay-Kandidaten──────┘
  VP8-Videotrack „Bildschirm“ + Datenkanal „input“
```

- **Relay** (`relay/relay.go`):
  - **kurzlebige Zugangsdaten je Sitzung**: Benutzername `<ablauf>:<mandant>:<sitzung>`, Passwort HMAC-SHA256 mit einem Server-Geheimnis; Gültigkeit höchstens 12 Stunden.
  - **Weiterleitungs-Richtlinie**: Der Relay leitet nur an sich selbst (beide Seiten im Relay-only-Modus) und an öffentliche Adressen weiter. Gesperrt sind privat, Loopback, Link-Local (einschließlich Cloud-Metadaten `169.254.169.254`), CGNAT, Multicast und unspezifiziert. Das ist der Schutz gegen SSRF über TURN.
- **Agent-Seite** (`rtc/rtc.go`):
  - ICE nur über TURN mit `ICETransportPolicyRelay`, mDNS aus;
  - ein VP8-Videotrack, Quelle ist eine vorab kodierte Testbild-Datei, 1920×1080 bei 30 fps und etwa 2,5 Mbit/s;
  - ein geordneter Datenkanal für Eingaben, im Spike als Echo zur Latenzmessung.
- **Browser-Seite** (`browser/viewer.html`): normales `RTCPeerConnection` mit `iceTransportPolicy: 'relay'`, ohne Plugin oder App. Gesteuert über Playwright (`browser/run.cjs`), nur im Test.
- **Lastgenerator** (`cmd/relayload`): N Sitzungen (Agent und Viewer, beide pion) in einem eigenen Prozess über denselben Relay. Damit lässt sich die CPU des Relays getrennt messen.

## 3. Technologien und Abhängigkeiten

| Komponente | Version | Lizenz | Rolle |
| --- | --- | --- | --- |
| pion/webrtc | v4.2.29 | MIT | WebRTC im Agent (Go). Für den Rust-Agent wäre webrtc-rs (MIT/Apache) das Gegenstück; nicht geprüft |
| pion/turn | v4.1.4 | MIT | TURN-Relay |
| pion/* (ice, dtls, srtp, sctp, rtp, …), wlynxg/anet, golang.org/x/* | siehe `go.sum` | MIT / BSD-3-Clause | transitive |
| ffmpeg mit libvpx | System | LGPL/GPL, **nur Testwerkzeug** | erzeugt die Testbild-Datei; wird nicht eingebunden oder verteilt |
| Playwright + Chromium | vorinstalliert | Apache-2.0 / BSD | **nur Test** |

Alle eingebundenen Bibliotheken sind permissiv und mit AGPL-3.0-only vereinbar. Es gibt keine kostenpflichtigen Dienste und keinen fremden STUN- oder TURN-Server: Der Test nutzt ausschließlich den eigenen Relay auf `127.0.0.1`.

## 4. Ausführen

Voraussetzungen: Go, `ffmpeg` mit libvpx, Node.js mit Playwright und Chromium. Unter Windows ist das nicht geprüft; dort am einfachsten in WSL. Im Ordner `poc/e-remote`:

```powershell
go test -count=1 -v ./...
$env:POC_E_SESSIONS = "10,25,50,100"; go test -count=1 -v -run TestRelayLoad -timeout 20m ./...
```

## 5. Ergebnisse (2026-11-30)

Umgebung: Linux-Cloud-Container mit 4 Kernen, Go 1.26.0, Chromium (Playwright). Alle Verbindungen laufen über Loopback, also ohne echtes Netz.

### Browser ↔ Agent nur über den Relay (`TestBrowserViewerRelayOnly`)

| Messgröße | Wert |
| --- | --- |
| Gewähltes Kandidatenpaar | lokal **relay**, entfernt **relay** (geprüft) |
| Auflösung | 1920×1080 |
| Dekodierte Bilder in 10 s | 239, Browser meldet 30 fps, 0 verworfen |
| Empfangene Bitrate | 2,0 Mbit/s |
| Verlorene Pakete | 0 |
| Eingabe-Latenz Browser → Agent → Browser über Datenkanal (p50 / p95 / max) | 1,2 / 1,5 / 2,4 ms (Loopback) |

### Zugangsdaten und Weiterleitung

| Test | Ergebnis |
| --- | --- |
| Browser mit **abgelaufenen** Zugangsdaten | keine Verbindung, kein Bild; Relay zählt die Ablehnung |
| Browser mit **falschem Passwort** | keine Verbindung, kein Bild (Relay lehnt die Nachrichtenintegrität ab) |
| TURN-Zuweisung mit falschem Passwort | abgelehnt |
| Weiterleitung an `169.254.169.254`, `10.0.0.1`, `127.0.0.2` über echtes TURN-Protokoll | abgelehnt (403) |
| Richtlinie für 12 Adressen (privat, Loopback, Link-Local, CGNAT, IPv6 ULA/Loopback, öffentlich) | wie erwartet |
| Gültigkeit der Zugangsdaten auf 12 h begrenzt, auch wenn 30 Tage verlangt | PASS |

### Relay-Last (`TestRelayLoad`, je Sitzung ein Videostrom von ≈ 2,5 Mbit/s)

| Sitzungen | verbunden | Nutzdaten am Viewer | RTP-Verlust | Relay-CPU |
| --- | --- | --- | --- | --- |
| 10 | 10 | 25 Mbit/s | 0,00 % | 0,06 Kerne |
| 25 | 25 | 63 Mbit/s | 0,00 % | 0,15 Kerne |
| 50 | 50 | 126 Mbit/s | 0,01 % | 0,30 Kerne |
| 100 | 100 | 216 Mbit/s (2,2 je Sitzung) | 8,4 % | 0,82 Kerne |

Bei 100 Sitzungen ist der **Lastgenerator** der Engpass: 200 WebRTC-Verbindungen mit SRTP in einem Prozess auf 4 Kernen. Der Relay brauchte weniger als einen Kern. Die Verluste lassen sich deshalb nicht dem Relay zuordnen. Über den Relay laufen die Daten zweimal (Agent → Relay → Relay → Viewer). Die Bandbreite pro Sitzung am Server ist also doppelt so hoch wie die Nutzdaten.

## 6. Studie: Was der Windows-Agent zusätzlich braucht

Das ist nicht umgesetzt. Hier steht, was Phase 1 lösen muss und welche Richtung empfohlen wird.

| Thema | Empfehlung / Stand | Risiko |
| --- | --- | --- |
| **Bildschirmaufnahme** | DXGI Desktop Duplication (Windows 8+, schnell, liefert geänderte Bereiche) oder Windows.Graphics.Capture (Windows 10 1903+). Die Aufnahme läuft **im Benutzerkontext** (Helferprozess pro Sitzung), nicht im SYSTEM-Dienst, weil der Dienst in Session 0 keinen Benutzerdesktop sieht. | R-004 |
| **UAC / Secure Desktop / Anmeldebildschirm** | **Nicht umgehen** (CLAUDE.md). Beim Wechsel auf den sicheren Desktop zeigt der Viewer einen Hinweis („Bestätigung am Gerät erforderlich“) statt des Bildes. Für eine Fernsteuerung auf dem Anmeldebildschirm bräuchte es einen Helfer im Winlogon-Kontext. Das ist sicherheitskritisch und braucht eine eigene Entscheidung. | neu R-028 |
| **Eingaben** | `SendInput` aus dem Benutzer-Helfer. UIPI verhindert Eingaben in höher privilegierte Fenster, das ist gewollt. Eingaben werden im Agent gegen die Sitzungsberechtigung geprüft (nur Anzeigen / Steuern). Der Datenkanal nimmt nur definierte Ereignistypen mit Größenlimit an. | |
| **Einwilligung und Sichtbarkeit** | Vor Sitzungsbeginn eine konfigurierbare Zustimmung des angemeldeten Benutzers mit Zeitlimit, und eine sichtbare Anzeige während der Sitzung, die sich jederzeit beenden lässt. Ob unbeaufsichtigter Zugriff erlaubt ist, wird pro Mandant und Gerät festgelegt. | |
| **Codec** | VP8 und VP9 sind lizenzfrei und in allen Browsern dekodierbar; für Text und Bildschirminhalte ist VP9 klar besser. AV1 ist effizienter, aber die Kodierung braucht viel CPU, außer mit neuer Hardware. **H.264-Kodierung im eigenen Agent vermeiden** wegen Patentlizenzen (R-023); Hardware-Encoder über Media Foundation nur nach rechtlicher Prüfung. Empfehlung: VP9 per libvpx (BSD) als Standard, VP8 als Rückfall. | R-023 |
| **Bitrate und Anpassung** | Sitzungen mit Bildschirminhalt brauchen typisch 0,5–4 Mbit/s je nach Bewegung. Die Staukontrolle (TWCC/REMB) des WebRTC-Stacks und Bildwiederholung nur bei Änderungen nutzen. | |
| **Audit** | Sitzungsbeginn und -ende, Techniker, Gerät, Berechtigung, Zustimmung, Dauer und Dateiübertragungen gehören ins Audit-Log. Eine Aufzeichnung des Bildes ist optional und standardmäßig aus (Datenschutz). | |
| **Direkte P2P-Verbindung** | Bleibt aus (Relay-only). Optional nach expliziter MSP-Aktivierung. Dann muss ICE auch lokale Kandidaten zulassen, was interne IP-Adressen des Geräts gegenüber dem Browser offenlegt. | |
| **Relay im Betrieb** | Eigener Dienst im Compose-Stack, UDP-Port nach außen (z. B. 3478) plus Portbereich für Relay-Adressen, TLS-TURN (`turns:`, TCP 443) als Rückfall für restriktive Netze. Bandbreite des Servers ist der Hauptkostentreiber, siehe 5. | |

## 7. Befunde

1. **Browser-Fernsteuerung nur über den eigenen Relay funktioniert** ohne Plugin, mit Standard-WebRTC und lizenzfreiem Codec. Das gewählte Kandidatenpaar war in jedem Lauf Relay ↔ Relay.
2. **TURN als SSRF-Werkzeug:** Ein Standard-TURN-Server leitet an jede Adresse weiter, auch an interne Dienste oder Cloud-Metadaten. Die Sperrliste muss Teil der Relay-Konfiguration sein (hier umgesetzt und getestet). Bei coturn entspricht das `denied-peer-ip`.
3. **Zugangsdaten:** Die übliche TURN-REST-Variante nutzt HMAC-SHA1 und protokolliert Benutzernamen auf Fehlerstufe. Im PoC sind sie eigen umgesetzt: HMAC-SHA256, Mandant und Sitzung im Benutzernamen, harte Obergrenze für die Gültigkeit. Im Benutzernamen stehen nur IDs, keine Namen. Er ist trotzdem im Klartext auf dem Netz sichtbar, das ist bei TURN so üblich.
4. **Relay-Kosten sind gering:** etwa 0,006 Kerne pro Sitzung mit 2,5 Mbit/s. Der begrenzende Faktor ist die Netzbandbreite des Servers, nicht die CPU. Bei 20 gleichzeitigen Sitzungen sind es etwa 100 Mbit/s am Server.

## 8. Grenzen und offene Fragen

- **Kein echtes Netz:** Loopback ohne Paketverlust, Latenz oder NAT. Die gemessenen 1–2 ms Eingabe-Latenz sind die untere Grenze. Über WAN kommen 2 × RTT zum Relay hinzu.
- **Kein echter Bildschirm:** Das Testbild ist ein synthetisches Muster. Bildschirmaufnahme, Encoder-Latenz und Bildqualität bei Text sind nicht gemessen.
- **Agent in Go, nicht Rust:** Der Spike nutzt pion, weil der Relay ebenfalls pion ist. Für den Rust-Agent müssen webrtc-rs oder libwebrtc (BSD) geprüft werden. Das ist eine Architekturfrage für Phase 1.
- **Kein TURN über TLS/TCP** getestet (`turns:` für Firmennetze, die UDP blockieren).
- **Keine Signalisierung über das Produkt:** Angebot und Antwort laufen im Test über einen lokalen HTTP-Endpunkt. Im Produkt laufen sie über den Agent-Kanal (PoC B) und das Portal mit Berechtigungsprüfung.
- **Nicht ausgeführt (`NOT RUN`):** govulncheck, staticcheck, Secret-Scanner, Test unter Windows, Test mit Firefox/Safari.
