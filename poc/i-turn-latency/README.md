# PoC I: Fernsteuerung über TURN auf Port 443 (TLS/TCP) im Vergleich zu UDP

Phase-1-Vorarbeit zu **E-09** („alles über Port 443“, TURN über TLS mit SNI-Weiterleitung). Frage: Wie stark leidet die Fernsteuerung, wenn das Bild über TURN auf TCP oder TLS statt über UDP läuft, und ab welcher Leitungsqualität ist das nicht mehr bedienbar?

Kurzantwort:
- **Bei guter Leitung gibt es keinen messbaren Unterschied.**
- **Bei Paketverlust ab etwa 1 % wird TCP/TLS deutlich schlechter als UDP. Ab etwa 3 % ist es nicht mehr bedienbar**: Das Bild hängt Sekunden hinterher, weil TCP jedes verlorene Paket nachliefert und sich die Daten dahinter stauen.
- **TLS auf 443 taugt als Rückfallweg, nicht als Standardweg.**

**Nachtrag (Abschnitt 8): Mit vier Maßnahmen ist die Fernsteuerung über Port 443 brauchbar.** Die Maßnahmen:
- TURN über **UDP 443** als Standardweg.
- Für den TLS-Rückfallweg: **Bitratenanpassung mit Frame-Dropping**, **kleine Sendepuffer** und **BBR auf dem Relay**.

Damit ist TLS/443 bei 1 % Verlust gleichwertig zu UDP. Bei 3 % Verlust bleibt es mit ca. 170 ms im Median bedienbar, statt Sekunden hinterherzuhängen.

## 1. Aufbau

Alles läuft auf einem Linux-Rechner in drei Netz-Namespaces. Das Netz des Rechners selbst wird nicht verändert.

```
poc-i-client  (Gerät und Techniker, Messprozess)   10.0.1.2
     │ veth, MTU 1500, ohne TSO/GSO/GRO
poc-i-wan     (Router; NFQUEUE verzögert, verwirft, Reihenfolge bleibt)
     │ veth
poc-i-server  (TURN-Relay pion/turn, SNI-Weiterleitung auf 443)   10.0.2.2
```

- **Gerät und Techniker** sind zwei WebRTC-Endpunkte (pion/webrtc) im Client-Namespace. Beide müssen über das Relay (nur `relay`-Kandidaten, wie „Relay-only“ als Standard). Jedes Bild läuft deshalb **zweimal über die gestörte Leitung**: einmal Gerät → Relay, einmal Relay → Techniker. Das entspricht dem Normalfall, dass Gerät und Techniker an verschiedenen Leitungen hängen.
- **Transporte:**

  | Name | Weg zum Relay |
  | --- | --- |
  | `udp` | TURN über UDP 3478 |
  | `tcp` | TURN über TCP 3478 |
  | `tls443` | TURN über TLS auf Port 443, über eine SNI-Weiterleitung (`sni.go`), wie in E-09 vorgesehen |

- **Bild:** VP8, 30 Bilder/s, vorab mit ffmpeg aus einem Testbild erzeugt, mit fester Bitrate. Die Bitraten sind 2,5 Mbit/s (1080p), 1 Mbit/s (1080p) und 0,5 Mbit/s (720p). Ist der Sender noch beschäftigt, wird ein Bild übersprungen, so wie bei einer echten Bildschirmaufnahme.
- **Eingaben** laufen über zwei Datenkanäle:
  - `input`: zuverlässig und geordnet, gedacht für Tastatur und Klicks.
  - `pointer`: unzuverlässig, ohne Wiederholung, gedacht für Mausbewegungen.

  Gemessen wird jeweils die Umlaufzeit (Techniker → Gerät → Techniker).
- **Staukontrolle:** CUBIC auf Gerät und Techniker. Das ist der Standard unter Windows und den meisten Linux-Systemen. Auf dem Relay ist es zum Vergleich einmal CUBIC und einmal BBR.

### Leitungsprofile (je Richtung und je Strecke)

| Profil | Verzögerung | Schwankung | Verlust |
| --- | --- | --- | --- |
| sauber | 0 | 0 | 0 |
| gut | 10 ms | ± 2 ms | 0,1 % |
| mittel | 25 ms | ± 10 ms | 1 % |
| schlecht | 50 ms | ± 20 ms | 3 % |
| sehr schlecht | 100 ms | ± 40 ms | 5 % |

Kontrolle der Störung über reinen TCP-Durchsatz einer Strecke (`TestTCPGoodputUnderProfiles`, CUBIC):

| Profil | Verbindungsaufbau (≈ 1 RTT) | TCP-Durchsatz | gemessener Verlust |
| --- | --- | --- | --- |
| sauber | 0 ms | 1036 Mbit/s | 0 % |
| gut | 23 ms | 40,8 Mbit/s | 0,08 % |
| mittel | 62 ms | 4,3 Mbit/s | 1,13 % |
| schlecht | 115 ms | 1,8 Mbit/s | 2,43 % |
| sehr schlecht | 242 ms | 0,3 Mbit/s | 6,35 % |

Die Werte passen zur bekannten Faustformel für TCP unter Verlust (Durchsatz ≈ Paketgröße / (RTT · √Verlust)). Die Störung wirkt also wie beabsichtigt.

## 2. Ergebnisse (2026-11-30, Cloud-Container, Kernel 6.18, 4 Kerne)

Messfenster 15 s je Zeile, nach 6 s Anlauf.

Spalten:
- **Bild p50/p95**: Zeit von der Aufnahme bis zum letzten Paket des Bildes beim Techniker.
- **> 200 ms oder fehlend**: Anteil der Bilder, die zu spät oder gar nicht ankamen.

### Relay mit CUBIC (Standard)

| Profil | Bitrate | Transport | Bild p50 | Bild p95 | > 200 ms oder fehlend | Eingabe zuverlässig p50 / p95 | Maus unzuverlässig p50 / Verlust |
| --- | --- | --- | --- | --- | --- | --- | --- |
| sauber | alle | alle | 1–2 ms | 2 ms | 0 % | 2 ms / 2 ms | 2 ms / 0 % |
| gut | 2.5M | udp | 26 ms | 27 ms | 0,2 % | 46 / 50 ms | 46 ms / 0,3 % |
| gut | 2.5M | tcp | 26 ms | 43 ms | 0 % | 47 / 53 ms | 46 ms / 0 % |
| gut | 2.5M | tls443 | 26 ms | 39 ms | 0 % | 46 / 52 ms | 46 ms / 0 % |
| gut | 1M / 0.5M | alle | 24–25 ms | 26–27 ms | 0–0,2 % | 46 / 50 ms | 46 ms / ≤ 0,4 % |
| mittel | 2.5M | udp | 69 ms | 290 ms | 17,1 % | 129 / 723 ms | 123 ms / 4,9 % |
| mittel | 2.5M | tcp | 850 ms | 3,9 s | 100 % | 1,4 / 4,2 s | 1,4 s / 9,5 % |
| mittel | 2.5M | tls443 | 882 ms | 1,4 s | 100 % | 926 ms / 1,4 s | 926 ms / 0 % |
| mittel | 1M | udp | 65 ms | 72 ms | 4,9 % | 125 / 248 ms | 121 ms / 3,7 % |
| mittel | 1M | tcp | 107 ms | 207 ms | 6,2 % | 171 / 285 ms | 170 ms / 0 % |
| mittel | 1M | tls443 | 119 ms | 344 ms | 21,8 % | 175 / 393 ms | 172 ms / 0 % |
| mittel | 0.5M | udp | 63 ms | 71 ms | 4,0 % | 124 / 477 ms | 119 ms / 3,3 % |
| mittel | 0.5M | tcp | 82 ms | 189 ms | 4,7 % | 146 / 247 ms | 145 ms / 0 % |
| mittel | 0.5M | tls443 | 80 ms | 136 ms | 0 % | 139 / 208 ms | 138 ms / 0 % |
| schlecht | 2.5M | udp | 138 ms | 515 ms | 39,7 % | 508 ms / 2,5 s | 254 ms / 10,8 % |
| schlecht | 2.5M | tcp | 3,3 s | 5,2 s | 100 % | 3,5 / 5,3 s | 3,5 s / 0 % |
| schlecht | 2.5M | tls443 | 6,8 s | 8,4 s | 100 % | 7,6 / 8,9 s | 7,6 s / 28,9 % |
| schlecht | 1M | udp | 132 ms | 498 ms | 23,9 % | 758 ms / 3,1 s | 252 ms / 11,2 % |
| schlecht | 1M | tcp | 3,7 s | 6,4 s | 100 % | 4,2 / 6,3 s | 3,6 s / 1,5 % |
| schlecht | 1M | tls443 | 3,5 s | 4,1 s | 100 % | 3,4 / 4,3 s | 3,4 s / 0 % |
| schlecht | 0.5M | udp | 129 ms | 492 ms | 14,4 % | 476 ms / 2,3 s | 250 ms / 11,7 % |
| schlecht | 0.5M | tcp | 1,8 s | 2,8 s | 100 % | 2,1 / 2,9 s | 2,1 s / 0 % |
| schlecht | 0.5M | tls443 | 1,3 s | 2,1 s | 100 % | 1,5 / 2,3 s | 1,5 s / 0 % |
| sehr schlecht | 2.5M | udp | 815 ms | 971 ms | 100 % | 10,3 / 13,0 s | 521 ms / 17,6 % |
| sehr schlecht | 1M | udp | 268 ms | 920 ms | 100 % | 6,3 / 12,5 s | 513 ms / 18,4 % |
| sehr schlecht | 0.5M | udp | 261 ms | 904 ms | 100 % | 4,0 / 5,4 s | 514 ms / 19,0 % |
| sehr schlecht | alle | tcp, tls443 | 4–14 s | 5–17 s | 100 % | 5–15 s oder Abbruch | 5–15 s / bis 100 % |

### Relay mit BBR (nur `tls443`)

| Profil | Bitrate | Bild p50 | Bild p95 | > 200 ms oder fehlend | Eingabe zuverlässig p50 / p95 |
| --- | --- | --- | --- | --- | --- |
| gut | alle | 24–26 ms | 27–48 ms | 0 % | 46–47 / 51–58 ms |
| mittel | 2.5M | 631 ms | 1,4 s | 85,6 % | 739 ms / 1,5 s |
| mittel | 1M | 87 ms | 384 ms | 12,4 % | 140 / 432 ms |
| mittel | 0.5M | 75 ms | 131 ms | 0,2 % | 137 / 208 ms |
| schlecht | 2.5M | 1,8 s | 2,7 s | 100 % | 1,9 / 2,7 s |
| schlecht | 1M | 1,7 s | 2,6 s | 100 % | 1,9 / 2,8 s |
| schlecht | 0.5M | 788 ms | 1,5 s | 96 % | 1,1 / 1,7 s |
| sehr schlecht | alle | 1,2–6,4 s | 2,7–8,9 s | 100 % | 1,7–12,2 s |

Weitere Tests:
- `TestSNIRouterRejectsUnknownName`: Die SNI-Weiterleitung lehnt unbekannte Namen ab. Grün.
- `TestTCPGoodputUnderProfiles`: siehe Tabelle oben. Grün.

## 3. Bewertung

1. **Gute Leitung (bis ca. 10 ms und 0,1 % Verlust je Strecke): TLS auf 443 ist gleichwertig zu UDP.** Das deckt Büro- und gute Heimanschlüsse ab.
2. **Mittlere Leitung (1 % Verlust):**
   - Über TCP/TLS ist 1080p mit 2,5 Mbit/s nicht bedienbar (fast 1 s Verzögerung, Spitzen bis 4 s).
   - Mit 0,5–1 Mbit/s bleibt es brauchbar (p50 80–120 ms).
   - UDP hält auch bei 2,5 Mbit/s die Hälfte der Bilder unter 70 ms, verliert aber Bilder.
3. **Schlechte Leitung (3 % Verlust, 50 ms):**
   - Über TCP/TLS laufen Bild und Eingaben **Sekunden hinterher**, auch bei 0,5 Mbit/s. Es bildet sich eine Warteschlange, die nicht mehr abgebaut wird.
   - UDP bleibt bei ca. 130 ms im Median, zeigt aber sichtbare Aussetzer (14–40 % der Bilder zu spät oder fehlend).
4. **Sehr schlechte Leitung (5 % Verlust, 100 ms):** Mit keinem Transport bedienbar. UDP bleibt noch am ehesten benutzbar: Mausbewegungen kommen nach etwa 0,5 s an.
5. **BBR auf dem Relay** halbiert bei TLS die Verzögerung unter Verlust ungefähr. Das ist eine Verbesserung, aber kein Ersatz für UDP. BBR betrifft nur die Strecke Relay → Techniker bzw. Relay → Gerät. Die Gegenrichtung bestimmt der Rechner auf der anderen Seite, also meist Windows mit CUBIC.
6. **Mausbewegungen über den unzuverlässigen Kanal** kommen bei UDP auch unter Verlust schnell an (Werte gehen verloren, werden aber vom nächsten ersetzt). Über TCP/TLS hilft „unzuverlässig“ nichts, weil TCP darunter trotzdem nachliefert. Der Kanal staut sich zusammen mit dem Bild.
7. **Zuverlässige Eingaben (Tastatur)** leiden bei UDP unter Verlust auch (p95 bis 3 s bei „schlecht“). SCTP wiederholt verlorene Pakete und wartet dabei in derselben, vom Bild ausgelasteten Leitung.

### Empfehlungen für Phase 1 (Entscheidung durch Timo, nichts davon ist beschlossen)

- **UDP bleibt der bevorzugte Weg.** Das Relay sollte TURN zusätzlich über **UDP auf Port 443** anbieten. UDP 443 ist ein anderer Port als TCP 443 und steht damit nicht im Konflikt mit dem Portal. Das passt zu „alles über 443“ und kommt durch viele Firewalls, die QUIC erlauben. TURN über UDP 3478 kann zusätzlich bleiben. TLS auf 443 ist der **Rückfallweg**, wenn UDP gesperrt ist. Die Reihenfolge regelt ICE automatisch (UDP-Kandidaten haben Vorrang).
- **Die Bitrate muss sich anpassen.** Der PoC sendet mit fester Bitrate. Echte Browser passen die Bitrate an (Staukontrolle für Medien), der Agent als Sender muss das auch tun. Über TCP/TLS sollte der Agent zusätzlich **hart begrenzen**, z. B. höchstens 1 Mbit/s, bei steigender Verzögerung weniger Bilder pro Sekunde und kleinere Auflösung. Ohne das stauen sich bei 1 % Verlust schon Sekunden auf.
- **Anzeige im Browser:** Der Techniker sollte sehen, über welchen Weg die Sitzung läuft (UDP oder TLS/443) und wie die Qualität ist, damit „langsam“ erklärbar ist.
- **Mausbewegungen** auf einem eigenen, unzuverlässigen Kanal; Tastatur und Klicks auf einem zuverlässigen Kanal.
- **BBR auf dem Relay-Server** als Einstellung der Referenz-VM prüfen. Das kostet nichts und hilft bei TLS. Vorher prüfen, wie sich das auf das Portal und das Agent-Gateway auf derselben VM auswirkt.

## 4. Ausführen

Nur Linux, als root (Netz-Namespaces, iptables, NFQUEUE). Go und ffmpeg mit libvpx werden gebraucht.

```sh
cd poc/i-turn-latency
sudo ./run.sh -test.run 'TestLatencyMatrix|TestTCPGoodput|TestSNI'
# Auswahl über Umgebungsvariablen:
sudo POC_I_DURATION=15s POC_I_TRANSPORTS=udp,tls443 POC_I_PROFILES=gut,mittel POC_I_BITRATES=1M ./run.sh -test.run TestLatencyMatrix
# Relay mit BBR:
sudo POC_I_SERVER_CC=bbr ./run.sh -test.run TestLatencyMatrix
# Folgeuntersuchung (Abschnitt 8): Bitratenanpassung, UDP 443, kleine Puffer
sudo POC_I_MODE=adaptive POC_I_DURATION=20s POC_I_WARMUP=10s POC_I_TRANSPORTS=udp443,tls443 ./run.sh -test.run TestLatencyMatrix
sudo POC_I_MODE=adaptive POC_I_DURATION=20s POC_I_WARMUP=10s POC_I_TRANSPORTS=tls443 \
  POC_I_TCP_LOWAT=16384 POC_I_RELAY_RCVBUF=65536 POC_I_SNI_RCVBUF=65536 POC_I_SERVER_CC=bbr ./run.sh -test.run TestLatencyMatrix
```

Ist CUBIC auf dem Rechner nicht freigegeben (`net.ipv4.tcp_allowed_congestion_control`), bricht `run.sh` ab. Mit `POC_I_ALLOW_CC=1` ergänzt das Skript CUBIC in der Liste. Das ist eine Einstellung des ganzen Rechners. In diesem Cloud-Container war das nötig, der Standard dort ist BBR.

Ohne root oder außerhalb von `run.sh` (Namespaces, Relay, Test-CA) werden die Tests übersprungen.

Kein CI-Workflow: Die GitHub-Runner erlauben zwar sudo, aber Netz-Namespaces mit NFQUEUE und die Messung unter fremder Last ergeben dort keine vergleichbaren Zahlen.

## 5. Befunde aus dem Messaufbau

Diese Befunde sind für spätere Messungen wichtig:

- **NFQUEUE auf Loopback verfälscht TCP:** Ein erster Aufbau mit NFQUEUE in der OUTPUT-Kette auf `lo` begrenzte TCP auf ca. 2 Mbit/s, auch ohne Störung. Ursache: Der Linux-Mechanismus gegen zu große Sendewarteschlangen (TCP Small Queues) wartet, bis Pakete die Warteschlange verlassen haben. Der Aufbau wurde deshalb auf einen Router-Namespace umgestellt; die Pakete werden dort in der FORWARD-Kette verzögert. Erste Ergebnisse aus dem alten Aufbau sind verworfen.
- **BBR als Standard verfälscht den Vergleich:** Der Cloud-Container nutzt BBR. BBR reagiert kaum auf Verlust, deshalb sah TCP besser aus als bei einem Windows-Gerät. Gemessen wird jetzt mit CUBIC auf den Endpunkten.
- **Eigener VP8-Paketierer:** Damit die Zeit je Bild messbar ist, verpackt der Test die Bilder selbst in RTP. Bei echten Browsern übernimmt das der Browser.

## 6. Nicht geprüft (`NOT RUN`) und Grenzen

- **Keine Anpassung der Bitrate** (fester Wert). Ergebnisse für TCP/TLS sind damit eher zu schlecht, Ergebnisse für UDP bei Verlust eher zu gut für die Bildqualität (verlorene Bilder statt geringerer Auflösung). Eine echte Anpassung ist Teil der Phase-1-Implementierung.
- **Kein echter Browser**, nur pion/webrtc auf beiden Seiten. Chrome/Edge/Firefox verhalten sich bei Wiederholungen, Puffer und Anpassung anders. Die Browser-Fähigkeit über das eigene Relay zeigt PoC E.
- **Synthetisches Testbild** statt echter Bildschirminhalte. Bildschirminhalte sind meist sparsamer, Videos im Bild teurer.
- **Kein echtes WAN:** gleichmäßig zufälliger Verlust, keine Verlust-Bündel, keine Bufferbloat-Router, kein Mobilfunk, keine Proxys oder TLS-Inspektion von Firmen-Firewalls.
- Nur Linux, nur ein Rechner; Relay, Gerät und Techniker teilen sich die CPU.
- UDP auf Port 443 ist seit der Folgeuntersuchung gemessen (Abschnitt 8). Firewalls mit Protokollprüfung, die auf UDP 443 nur QUIC durchlassen, sind nicht nachgestellt; dort greift der TLS-Rückfallweg.
- Keine Messung über mehrere Minuten (Fenster 15 s). Langzeitverhalten und das Erholen nach einer Störung wurden nicht gemessen.
- Kein Lasttest des Relays mit vielen TLS-Sitzungen (Relay-Last mit UDP: PoC E).
- `govulncheck`: `NOT RUN` (nicht installiert, kein Netz für die Installation geprüft).

## 7. Prüfungen

- `go vet ./...` und `gofmt -l .`: ohne Befund.
- Lizenzen aller verwendeten Module (aus `go list -deps`, LICENSE-Dateien geprüft): pion/* MIT, florianl/go-nfqueue MIT, mdlayher/netlink und socket MIT, wlynxg/anet BSD-3-Clause, google/uuid BSD-3-Clause, golang.org/x/* BSD-3-Clause. Alle verträglich mit AGPL-3.0-only. Keine Kosten, keine Verbindungen nach außen (alles innerhalb der Namespaces).
- Test-Zugangsdaten des Relays (`poc-i` / `nur-fuer-den-test`) und die Test-CA gelten nur im PoC. Die CA wird bei jedem Lauf neu erzeugt und danach gelöscht.

## 8. Folgeuntersuchung: Fernsteuerung über Port 443 brauchbar machen (2026-11-30)

Auftrag: E-09 („alles über 443“) bleibt bestehen. Gesucht waren Wege, die Fernsteuerung über 443 auch bei schlechteren Leitungen bedienbar zu halten.

### Was eingebaut wurde

| Maßnahme | Umsetzung im PoC | Was sie bewirkt |
| --- | --- | --- |
| **TURN über UDP 443** | Das Relay hört zusätzlich auf UDP 443 (`relay.go`), Transport `udp443`. | Gleicher Port wie das Portal, aber UDP, also kein Konflikt mit TCP 443. In der Firewall genügt „443 TCP und UDP“. |
| **Bitratenanpassung** | Der Sender schätzt die Bandbreite mit Google Congestion Control (pion/interceptor `gcc`, wie in Chrome) aus den TWCC-Rückmeldungen des Empfängers. Er wechselt am nächsten Schlüsselbild zwischen sieben vorab kodierten Stufen (0,24 bis 2,5 Mbit/s, 360p bis 1080p). | Unter Last sinkt die Qualität statt der Reaktionszeit. |
| **Frame-Dropping** | Liegt der Sender mehr als 100 ms über der Schätzung, verwirft er das nächste Bild (außer Schlüsselbildern). Der Pacer puffert nicht (`NoOpPacer`). | Weniger Bilder pro Sekunde statt wachsender Warteschlange. |
| **Kleine Sendepuffer** | `TCP_NOTSENT_LOWAT` = 16 KB auf Gerät und Relay. Empfangspuffer der Relay-Sockets und der SNI-Weiterleitung je 64 KB. | Ohne das puffert der Kernel bis zu mehrere MB, das sind bei 1 Mbit/s mehrere Sekunden. |
| **BBR auf dem Relay** | `tcp_congestion_control=bbr` im Relay-Namespace | BBR reagiert weniger stark auf zufälligen Verlust als CUBIC. Das betrifft nur die Strecken vom Relay weg. |
| Schlüsselbilder begrenzt | Alle Stufen haben feste Schlüsselbilder alle 2 s (`-g 60 -keyint_min 60`), das größte hat 60 KB (1080p). | Die Stufen sind wechselbar, und es gibt keine zusätzlichen Spitzen. Kein eigener Vergleich gemessen. |

Die Abstände der Stufen sind kleiner als Faktor 1,5. GCC erhöht die Schätzung höchstens auf das 1,5-Fache der tatsächlich empfangenen Rate. Bei größeren Sprüngen bleibt der Sender sonst auf einer niedrigen Stufe hängen (im ersten Versuch beobachtet).

### Ergebnisse

Je Zeile ein Lauf mit 20 s Messfenster nach 10 s Anlauf. Die Leitungsprofile sind dieselben wie in Abschnitt 1, Staukontrolle der Endpunkte ist CUBIC.

Spalten:
- **Bilder/s rechtzeitig**: Bilder, die innerhalb von 200 ms beim Techniker waren. Das Maximum ist 30.
- **zu spät oder verloren**: Anteil der *gesendeten* Bilder. Absichtlich verworfene Bilder zählen hier nicht, sie senken stattdessen die Bilder/s.

Bei „sehr schlecht“ liegt allein die Laufzeit schon bei 2 × 100 ms ± Schwankung. 200 ms sind dort physikalisch kaum erreichbar.

| Profil | Weg | Bild p50 | Bild p95 | Bilder/s rechtzeitig | zu spät oder verloren | gesendet | Eingabe zuverlässig p50 / p95 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| gut | vorher TLS 443, fest 2,5 Mbit/s | 26 ms | 39 ms | – | 0 % | 2,5 Mbit/s | 46 / 52 ms |
| gut | **UDP 443, adaptiv** | 25 ms | 27 ms | 29,8 | 0,7 % | 2,1 Mbit/s | 46 / 50 ms |
| gut | **TLS 443, alle Maßnahmen** | 25 ms | 35 ms | 29,1 | 0 % | 1,5 Mbit/s | 46 / 51 ms |
| mittel | vorher TLS 443, fest 2,5 Mbit/s | 882 ms | 1,4 s | – | 100 % | – | 926 ms / 1,4 s |
| mittel | **UDP 443, adaptiv** | 66 ms | 71 ms | 26,0 | 13,5 % | 1,8 Mbit/s | 125 / 283 ms |
| mittel | TLS 443, nur Anpassung | 70 ms | 216 ms | 28,1 | 5,4 % | 0,54 Mbit/s | 134 / 257 ms |
| mittel | TLS 443, Anpassung + kleine Puffer | 76 ms | 132 ms | 30,0 | 0,2 % | 0,68 Mbit/s | 139 / 203 ms |
| mittel | **TLS 443, alle Maßnahmen** | 76 ms | 142 ms | 29,7 | 1,0 % | 0,68 Mbit/s | 134 / 202 ms |
| schlecht | vorher TLS 443, fest 0,5 Mbit/s (bester Wert) | 1,3 s | 2,1 s | – | 100 % | – | 1,5 / 2,3 s |
| schlecht | **UDP 443, adaptiv** | 119 ms | 135 ms | 17,3 | 8,9 % | 0,15 Mbit/s | 692 ms / 2,8 s |
| schlecht | TLS 443, nur Anpassung | 290 ms | 1,0 s | 7,7 | 70,5 % | 0,22 Mbit/s | 471 ms / 1,2 s |
| schlecht | TLS 443, Anpassung + kleine Puffer | 178 ms | 336 ms | 17,4 | 40,2 % | 0,24 Mbit/s | 335 / 498 ms |
| schlecht | **TLS 443, alle Maßnahmen** | 165 ms | 392 ms | 19,4 | 32,3 % | 0,24 Mbit/s | 340 / 614 ms |
| sehr schlecht | vorher TLS 443, fest 0,5 Mbit/s (bester Wert) | 4,2 s | 5,1 s | – | 100 % | – | 4,8 / 6,2 s |
| sehr schlecht | **UDP 443, adaptiv** | 245 ms | 269 ms | 0,1 | 99,8 % | 0,16 Mbit/s | 16,7 / 19,9 s |
| sehr schlecht | TLS 443, Anpassung + kleine Puffer | 4,1 s | 4,9 s | 0 | 100 % | 0,16 Mbit/s | 4,2 / 5,6 s |
| sehr schlecht | **TLS 443, alle Maßnahmen** | 488 ms | 1,1 s | 0 | 100 % | 0,17 Mbit/s | 925 ms / 2,1 s |

Gegenprobe nur mit kleinen Puffern, ohne Anpassung (feste 1 Mbit/s, TLS 443, Relay CUBIC):

| Profil | Bild p50 | Bild p95 | Bilder > 200 ms oder fehlend |
| --- | --- | --- | --- |
| mittel | 102 ms (vorher 119 ms) | 442 ms | 17,5 % |
| schlecht | 808 ms (vorher 3,5 s) | 1,5 s | 100 % |
| sehr schlecht | 3,4 s (vorher 4,8 s) | 4,8 s | 100 % |

Kleine Puffer allein helfen also. Entscheidend ist aber die Kombination mit der Bitratenanpassung.

### Bewertung

1. **UDP 443 verhält sich wie UDP 3478.** Es ist dasselbe Verfahren auf einem anderen Port. Damit ist UDP der Standardweg auch unter „alles über 443“.
2. **TLS 443 mit allen Maßnahmen ist bei mittlerer Leitung gleichwertig zu UDP:** 76 ms Median, volle 30 Bilder/s, kaum verspätete Bilder. Vorher waren es knapp 0,9 s.
3. **Bei schlechter Leitung (3 % Verlust je Strecke) bleibt TLS 443 bedienbar, mit Abstrichen:**
   - etwa 170 ms Verzögerung im Median
   - 17–19 Bilder/s
   - niedrigste Auflösung
   - Tastatureingaben um 0,3–0,6 s

   Vorher waren es 1,3–7 s.
4. **Sehr schlechte Leitung:** Mit allen Maßnahmen liegt TLS bei ca. 0,5 s (vorher 4 s und mehr). UDP liegt bei 0,25 s, die Untergrenze ist 0,2 s. Das reicht für Hilfe am Telefon, nicht für flüssiges Arbeiten.
5. **BBR auf dem Relay** bringt den größten Gewinn bei sehr schlechter Leitung (4,1 s → 0,5 s). Bei mittlerer Leitung ist kein Unterschied messbar.
6. **GCC ist bei zufälligem Verlust vorsichtig.** Bei 3 % Verlust je Strecke fällt die Schätzung auf die unterste Stufe, auch über UDP (0,15 Mbit/s). Die Bilder kommen dann zwar schnell, aber klein. Für Bildschirminhalte wäre eine bessere Abwägung möglich, z. B. eine Mindestbitrate oder Fehlerkorrektur (FEC). Das ist nicht untersucht.
7. **Zuverlässige Eingaben über UDP leiden bei hohem Verlust stärker als über TLS mit allen Maßnahmen.** Bei „schlecht“ liegt der p95 über UDP bei 2,8 s und über TLS bei 0,6 s. Ursache ist die Wiederholung im SCTP-Datenkanal. Mausbewegungen sollten deshalb über den unzuverlässigen Kanal laufen. Für Tastatureingaben ist eine kurze Wiederholung auf Anwendungsebene zu prüfen.

### QUIC und WebTransport (bewertet, nicht gemessen)

- **QUIC läuft über UDP.** Wo UDP gesperrt ist, ist auch QUIC gesperrt. Für genau den Fall, in dem der TLS-Rückfallweg nötig ist, hilft QUIC deshalb nicht. Wo UDP 443 offen ist, reicht TURN über UDP 443 mit normalem WebRTC.
- **WebTransport** (QUIC im Browser) bringt keine fertige Bildübertragung mit. Bild, Kodierung, Anpassung und Wiederholung müssten selbst gebaut werden (WebCodecs im Browser, eigener Server statt TURN). Das wäre eine Abkehr von der beschlossenen WebRTC-Richtung (ADR-0010) und ein großes Eigenprojekt. Browser-Unterstützung: Chrome, Edge und Firefox; Safari erst seit kurzem. Für Go gäbe es `quic-go`/`webtransport-go` (MIT), im Rust-Agent eine weitere große Abhängigkeit.
- **Media over QUIC (MoQ)** ist noch ein IETF-Entwurf.
- **Empfehlung:** Nicht für 1.0. Später neu bewerten, wenn MoQ standardisiert ist.

### Empfehlung für Phase 1 (Entscheidung durch Timo)

1. Relay: TURN auf **UDP 443 und TLS 443** (SNI-Weiterleitung). UDP 3478 optional zusätzlich. Firewall-Regel beim Kunden: „ausgehend 443 TCP und UDP“.
2. Agent (Bildsender):
   - Bandbreitenschätzung (GCC über TWCC) und Bitratenanpassung mit Frame-Dropping. Der Encoder stellt Bitrate, Bildrate und Auflösung live nach.
   - Kein Pacer-Puffer.
   - Bei TCP-Weg kleiner Sendepuffer.
   - **Zu prüfen in Phase 1:** ob webrtc-rs (E-07) eine Bandbreitenschätzung mitbringt oder sie ergänzt werden muss.
   - Unter Windows gibt es kein `TCP_NOTSENT_LOWAT`. Dort ist das Verhalten des Sendepuffers (Windows passt ihn selbst an die Leitung an) eigens zu messen.
3. Relay-Server:
   - `TCP_NOTSENT_LOWAT` und kleine Empfangspuffer für die Relay-Sockets.
   - Kleiner Empfangspuffer in der SNI-Weiterleitung bzw. im Reverse Proxy.
   - BBR als Staukontrolle für die Relay-VM, vorher Wirkung auf Portal und Agent-Gateway prüfen.
4. Browser: Anzeige von Weg (UDP/TLS) und Qualität. Mausbewegungen unzuverlässig, Tastatur zuverlässig.

### Grenzen dieser Folgeuntersuchung (`NOT RUN`)

- Ein Lauf je Zeile (20 s). Die Werte schwanken zwischen Läufen; Trends sind belastbar, Einzelwerte nicht. Beispiel: „gut, TLS, nur Anpassung“ schätzte im Hauptlauf 1,15 Mbit/s, im Vorlauf 1,96 Mbit/s.
- **Vorab kodierte Stufen statt echtem Encoder.** Ein echter Encoder passt stufenlos an, und ein verworfenes Bild bricht die Kette der Bezugsbilder nicht. Hier wird ein Encoder nur nachgebildet.
- Bandbreitenschätzung von pion (Go), nicht von webrtc-rs oder einem Browser.
- Kein Windows-Sender; `TCP_NOTSENT_LOWAT` wurde für die Namespaces systemweit gesetzt (`sysctl`), nicht je Socket.
- Keine Firewall mit Protokollprüfung (UDP 443 nur für QUIC), keine TLS-Inspektion.
- QUIC/WebTransport nur bewertet, nicht gemessen.
- Keine Fehlerkorrektur (FEC, RED) und keine Mindestbitrate untersucht.
