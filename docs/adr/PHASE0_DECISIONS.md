# Offene Entscheidungen nach Phase 0

**Stand:** 2026-11-30, alle 14 Punkte von Timo entschieden (✅ in der Tabelle). Die Abschnitte unten zeigen die ursprünglichen Optionen und Empfehlungen.
**Für:** Timo
**Zweck:** Alle Punkte aus Phase 0, die eine Entscheidung von dir brauchen. Pro Punkt stehen hier die Optionen, ihre Vor- und Nachteile, meine Empfehlung und wie dringend der Punkt für Phase 1 ist. Du entscheidest die Punkte einzeln, in der Reihenfolge der Tabelle.

**Dringlichkeit:**
- 🔴 **vor Start Phase 1:** blockiert die ersten Bausteine (Datenbank, Agent-Verbindung, Betrieb).
- 🟠 **früh in Phase 1:** wird in den ersten Wochen gebraucht oder hat lange Vorlaufzeit.
- 🟢 **später:** erst nötig, wenn das jeweilige Modul gebaut wird.

Quellen sind die PoC-Berichte unter `poc/`, `docs/adr/OPEN_DECISIONS.md` und `docs/security/RISK_REGISTER.md`. Zahlen ohne Messung sind als Schätzung markiert.

## Übersicht

| Nr. | Thema | Dringlichkeit | Empfehlung in einem Satz |
| --- | --- | --- | --- |
| E-01 | ADR-0022: Mandantentrennung in der Datenbank freigeben | ✅ | **Entschieden 2026-11-30: freigegeben, Details in Phase 1** (PR #16). |
| E-02 | Messwerte: Aufbewahrung und Verdichtung | ✅ | **Entschieden 2026-11-30: ausgewogen** (Rohwerte 48 h, 5-Minuten-Werte 30 Tage, Stundenwerte 13 Monate, kompaktes Format). |
| E-03 | Reverse Proxy und Agent-Verbindung | ✅ | **Entschieden 2026-11-30: Proxy reicht nur durch**, Gateway prüft Zertifikate selbst; eigener Port als dokumentierte Alternative. |
| E-04 | Zielgröße der Server-VM für Leistungsaussagen | ✅ | **Entschieden 2026-11-30: Referenz-VM 4 Kerne, 16 GB RAM, 500 GB SSD.** Leistungsaussagen nur für diese Größe; ob 10.000 Geräte darauf erreichbar sind, zeigen die Messungen in Phase 1. |
| E-05 | Code-Signatur: SignPath-Antrag stellen | ✅ | **Entschieden 2026-11-30: kurz vor dem ersten Release beantragen.** |
| E-06 | Fernsteuerung: Zustimmung des Benutzers | ✅ | **Entschieden 2026-11-30: Zustimmung standardmäßig an**, unbeaufsichtigter Zugriff pro Mandant/Gerätegruppe einschaltbar. |
| E-07 | Fernsteuerung: WebRTC-Bibliothek im Rust-Agent | ✅ | **Entschieden 2026-11-30: webrtc-rs**, libwebrtc als Rückfall nach Reifetest. |
| E-08 | Fernsteuerung: Video-Codec | ✅ | **Entschieden 2026-11-30: VP9 Standard, VP8 Rückfall**, kein H.264. |
| E-09 | Fernsteuerung: Ports des Relays | ✅ | **Entschieden 2026-11-30: alles über Port 443** mit SNI-Weiterleitung (Portal, Agent-Gateway, TURN über TLS). TURN über TLS/TCP ist in Phase 1 auf Latenz zu testen. |
| E-10 | Plugins: Native Plugins in 1.0? | ✅ | **Entschieden 2026-11-30: ja, native Plugins in 1.0.** Voraussetzung: eigener PoC für die Prozess-Sandbox unter Windows (AppContainer/LPAC, Job Object) und Linux sowie ein ADR, bevor native Plugins umgesetzt werden. Nachtrag 2026-12-05: PoC H erledigt, ADR-0023 von Timo freigegeben (Accepted). |
| E-11 | Plugins: WASM-Runtime | ✅ | **Entschieden 2026-11-30: wasmtime im Agent/Collector, wazero im Go-Server.** |
| E-12 | Plugins: Cache für vorkompilierte Module (R-029) | ✅ | **Entschieden 2026-11-30: kein Cache in 1.0.** |
| E-13 | Plugins: Updates ohne neue Freigabe? | ✅ | **Entschieden 2026-11-30: jede Version braucht Freigabe; Ein-Klick ohne neue Rechte**; Automatik pro Plugin einschaltbar, standardmäßig aus. |
| E-14 | Datenbank-Benachrichtigungen (R-024) | ✅ | **Entschieden 2026-11-30: Datenbankzugang nur für Projektrollen, IDs bleiben** (kein Befehlsinhalt). |

Bereits entschieden und hier nicht mehr aufgeführt: R-027 (Geräte ohne TPM erlaubt, sichtbar markiert) und R-028 (Fernsteuerung von UAC und Anmeldebildschirm nicht in 1.0).

---

## E-01 ADR-0022: Mandantentrennung in der Datenbank freigeben 🔴

**Worum geht es?** Alle Kunden (Mandanten) liegen in einer gemeinsamen Datenbank. Die Datenbank selbst sorgt dafür, dass jede Anfrage nur die Zeilen des eigenen Mandanten sieht (RLS). Dafür muss sie wissen, für welchen Mandanten gerade gearbeitet wird. PoC A hat gezeigt: Eine einfache Variable reicht nicht. Eine SQL-Injection kann sie umstellen und so fremde Kundendaten lesen. ADR-0022 schlägt deshalb einen **signierten** Mandanten-Ausweis vor. Er gilt nur für eine Datenbankverbindung und nur 60 Sekunden. Gefälschte oder kopierte Ausweise werden abgelehnt. Das ist im PoC getestet (13 Tests, darunter Angriffe).

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Freigeben wie vorgeschlagen**, offene Detailpunkte als erste Aufgaben in Phase 1 | Grundlage für alles Weitere steht; im PoC gegen Angriffe getestet; keine Kosten | Detailpunkte (Schlüsselwechsel, Systemjobs, partitionierte Tabellen) sind noch nicht durchgespielt |
| B. Erst die Detailpunkte in einem weiteren PoC klären, dann freigeben | Vollständiger belegt | Phase 1 kann die Datenbankschicht erst danach beginnen (etwa 1–2 Tage Verzug) |
| C. Einfachere Variante ohne Signatur | Weniger Code | Im PoC durch SQL-Injection umgangen; widerspricht CLAUDE.md Abschnitt 3. **Nicht empfohlen.** |

**Einschränkung bei Option A und B:** Ein Verbindungs-Pooler im Transaktionsmodus (PgBouncer) ist nicht möglich. Für eine einzelne VM ist das kein Nachteil.

**Empfehlung: A.** Die Kernfrage (Schutz gegen Manipulation) ist belegt. Die offenen Punkte sind Umsetzungsdetails. Sie werden in Phase 1 mit Tests erledigt, bevor die erste Fachtabelle entsteht.

**Was danach passiert:** Ich stelle einen PR, der ADR-0022 auf „Accepted“ setzt. Den mergst du, so wie es unsere Regel ist.

---

## E-02 Messwerte: Aufbewahrung und Verdichtung 🔴

**Worum geht es?** PoC F hat gezeigt: Wenn 10.000 Geräte jede Minute 20 Messwerte schicken, kommen etwa **38 GB pro Tag** an Rohdaten zusammen. Eine Woche Rohdaten wären rund 270 GB. Das ist auf einer einzelnen VM der erste Engpass, noch vor CPU oder Netz.

Die übliche Lösung: Rohwerte nur kurz behalten und für die Langzeitansicht verdichten, also pro 5 Minuten oder Stunde Minimum, Maximum und Durchschnitt speichern. Dazu kommt ein kompakteres Format mit einer Zeile je Gerät und Minute statt einer Zeile je Messwert. Alte Tage werden als ganze Partition gelöscht, nicht Zeile für Zeile.

| Option | Speicher (Schätzung, 10.000 Geräte) | Vorteile | Nachteile |
| --- | --- | --- | --- |
| A. Sparsam: Rohwerte 24 h, Stundenwerte 90 Tage | ca. 10–15 GB | sehr klein | Kurze Spitzen (wenige Minuten) sind nach einem Tag weg; kein Jahresvergleich |
| **B. Ausgewogen: Rohwerte 48 h, 5-Minuten-Werte 30 Tage, Stundenwerte 13 Monate**, kompaktes Format | ca. 60–100 GB | Fehlersuche über ein Wochenende möglich; Monatsberichte mit 5-Minuten-Auflösung; Jahresvergleich | Etwas mehr Aufwand für die Verdichtungsjobs |
| C. Großzügig: Rohwerte 7 Tage, Verdichtung wie B | ca. 120 GB (kompaktes Format), ohne kompaktes Format über 300 GB | Volle Auflösung eine Woche lang | Große Platten nötig; Sicherung und Wiederherstellung dauern lange |

Die Speicherwerte sind **grob geschätzt** (alle Optionen mit kompaktem Format, eine Zeile je Gerät und Minute mit ca. 200 Byte), nicht gemessen. Die Messung folgt in Phase 1 mit dem echten Datenmodell. Bei weniger Geräten oder selteneren Messungen sinkt der Bedarf entsprechend.

**Zusatzfrage:** Dürfen MSPs die Zeiten innerhalb fester Grenzen selbst ändern, z. B. Rohwerte 24 h bis 7 Tage? Empfehlung: ja, mit B als Standard und einer Anzeige, wie viel Speicher die Einstellung kostet.

**Empfehlung: B**, und einstellbar innerhalb von Grenzen.

---

## E-03 Reverse Proxy und Agent-Verbindung 🔴

**Worum geht es?** Agents weisen sich mit einem Gerätezertifikat aus (mTLS). Nur so weiß der Server sicher, welches Gerät und welcher Mandant spricht. Packt ein Reverse Proxy (z. B. Caddy, Nginx, Traefik) die Verbindung aus, geht das Zertifikat verloren. Er reicht dann höchstens einen Header weiter, und den kann man fälschen (R-021).

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Agent-Gateway prüft TLS selbst; der Proxy leitet die Agent-Verbindungen nur durch (TCP/SNI-Passthrough)** | Gerätezertifikat kommt sicher an; so in PoC B getestet | Proxy muss Passthrough können (Caddy mit Layer-4-Modul, Nginx `stream`, Traefik TCP, HAProxy: alle kostenlos) |
| B. Eigener Port oder eigene IP nur für Agents, ohne Proxy | Am einfachsten und klarsten | Zusätzlicher offener Port in der Firewall |
| C. Proxy prüft die Zertifikate und reicht Header weiter | Ein zentraler Punkt für TLS | Fälschbare Header, zweite Stelle mit CA-Vertrauen. **Nicht empfohlen.** |

**Empfehlung: A als Standard, B als dokumentierte Alternative.** Das legt fest, wie die Docker-Compose-Vorlage aussieht. Deshalb ist der Punkt früh wichtig.

---

## E-04 Zielgröße der Server-VM 🟠

**Worum geht es?** Bisher dürfen wir keine Aussage wie „10.000 Geräte unterstützt“ machen (R-011). PoC F lief auf einem Testrechner mit 4 Kernen, auf dem Simulator und Server zusammen liefen. Für belastbare Zahlen brauchen wir eine **Referenz-VM**, gegen die wir in Phase 1 regelmäßig messen.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| A. Klein: 4 Kerne, 16 GB RAM, 500 GB SSD | Günstig für kleine MSPs | 10.000 Geräte damit vermutlich nicht erreichbar |
| **B. Mittel: 8 Kerne, 32 GB RAM, 1 TB SSD** | Realistisch für 10.000 Geräte mit Empfehlung E-02/B (nicht gemessen) | Kosten für den Betreiber höher |
| C. Gestaffelt: Profile 1.000 / 5.000 / 10.000 Geräte mit je eigener Größe | Ehrliche Angaben für jede Größe | Drei Profile müssen gemessen und gepflegt werden |

**Empfehlung: C, beginnend mit B als erstem Profil.** Die Messungen laufen auf gemieteter oder eigener Hardware. Für das Projekt entstehen keine Lizenzkosten. Die Mietkosten für Testläufe entscheidest du.

---

## E-05 Code-Signatur: SignPath-Antrag 🟠

**Worum geht es?** Windows warnt bei unsignierten Programmen. Das hast du beim TPM-Test mit `Unblock-File` gesehen. Für den Agent brauchen wir eine kostenlose Code-Signatur. Die SignPath Foundation signiert Open-Source-Projekte kostenlos, prüft aber, ob das Projekt passt. Bei Fernwartungssoftware ist das nicht selbstverständlich (O-002, R-009).

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Jetzt beantragen** | Klarheit früh; Prüfung kann Wochen dauern | Antrag braucht etwas Vorbereitung (ich entwerfe den Text) |
| B. Erst kurz vor dem ersten Release | Kein Aufwand jetzt | Release kann sich verzögern, wenn abgelehnt |
| C. Ohne Signatur veröffentlichen (Prüfsummen) | Keine Abhängigkeit | Warnungen, SmartScreen, Virenscanner; schlecht für MSPs |

**Empfehlung: A.** Ich entwerfe den Antrag. Abschicken musst du selbst, weil das eine Nachricht nach außen ist.

---

## E-06 Fernsteuerung: Zustimmung des Benutzers 🟠

**Worum geht es?** Darf ein Techniker eine Fernsteuerung starten, ohne dass die Person am Gerät zustimmt? Das ist eine Produkt-, Datenschutz- und Sicherheitsfrage. Für Server und unbenutzte Geräte braucht man den unbeaufsichtigten Zugriff. An Arbeitsplätzen erwarten viele Kunden eine Zustimmung.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Zustimmung standardmäßig an; unbeaufsichtigter Zugriff pro Mandant oder Gerätegruppe einschaltbar** | Sicherer Standard („alles kann, nichts muss“); flexibel | MSP muss für Server einmal umstellen |
| B. Unbeaufsichtigt standardmäßig an | Bequem für Techniker | Unsicherer Standard; Datenschutzrisiko |
| C. Immer Zustimmung | Maximal transparent | Server und leere Geräte nicht fernsteuerbar |

In allen Fällen gilt: Während der Sitzung ist eine sichtbare Anzeige am Gerät da, die Sitzung lässt sich beenden, und alles landet im Audit-Log.

**Empfehlung: A.**

---

## E-07 Fernsteuerung: WebRTC-Bibliothek im Rust-Agent 🟠

**Worum geht es?** PoC E hat den Bildstrom mit einer Go-Bibliothek (pion) gezeigt. Der Agent ist aber in Rust geschrieben, das ist festgelegt. Wir brauchen dort eine WebRTC-Bibliothek.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. webrtc-rs** (reines Rust, MIT/Apache) | Passt zur Agent-Sprache; kein C++ | Weniger verbreitet; Reife für Bildschirmübertragung zu prüfen |
| B. libwebrtc von Google (BSD) über Rust-Anbindung | Sehr ausgereift, gleiche Technik wie Chrome | Großer C++-Build, schwer zu bauen und zu aktualisieren |
| C. Kleiner Hilfsprozess in Go (pion) neben dem Rust-Agent | Im PoC bewährt | Zweite Sprache im Agent; weicht von der Architekturentscheidung ab |

**Empfehlung: A** mit einem kurzen Test zu Beginn der Fernsteuerungs-Arbeit, B als Rückfall. C würde die Architekturentscheidung „Agent in Rust“ aufweichen und bräuchte ein ADR.

---

## E-08 Fernsteuerung: Video-Codec 🟢

**Worum geht es?** Das Bild wird komprimiert übertragen. H.264 ist verbreitet, aber patentbelastet (R-023). VP8, VP9 und AV1 sind lizenzfrei.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. VP9 Standard, VP8 Rückfall** | Lizenzfrei; VP9 ist deutlich besser bei Text und Bildschirminhalten; läuft in allen Browsern | Mehr CPU-Last beim Kodieren als VP8 |
| B. Nur VP8 | Einfach; im PoC getestet | Schlechtere Bildqualität bei gleicher Bandbreite |
| C. H.264 über Hardware-Encoder | Wenig CPU-Last | Rechtliche Prüfung nötig; möglicherweise Lizenzkosten. **Nicht empfohlen.** |

**Empfehlung: A.** AV1 später prüfen, wenn Hardware-Unterstützung verbreitet ist.

---

## E-09 Fernsteuerung: Ports des Relays 🟠

**Worum geht es?** Das selbst gehostete Relay (TURN) braucht offene Ports. Standard ist UDP 3478 plus ein Portbereich für die Datenströme. In Firmennetzen ist UDP oft gesperrt. Dann hilft nur TURN über TLS auf Port 443. Port 443 belegt aber meist schon das Portal.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. UDP 3478 + Portbereich (z. B. 49160–49200); TURN über TLS auf einer zweiten IP oder Port 5349** | Klar getrennt, einfach zu betreiben | Restriktive Netze, die nur 443 erlauben, brauchen die zweite IP |
| B. Alles über 443 mit SNI-Weiterleitung (wie E-03) | Funktioniert fast überall | Komplexere Proxy-Konfiguration |
| C. Nur UDP | Am einfachsten | Fernsteuerung aus vielen Firmennetzen nicht möglich |

**Empfehlung: A als Standard, B als dokumentierte Option.** Die Bandbreite ist der Kostentreiber: ca. 2 Mbit/s je Sitzung und Richtung, am Server doppelt.

---

## E-10 Plugins: Native Plugins in 1.0? 🟢

**Worum geht es?** Native Plugins sind fertig kompilierte Programme. Sie können mehr als WASM-Plugins, brauchen aber eine starke Betriebssystem-Sandbox. Unter Windows wären das AppContainer und Job Object. PoC G hat diese nur beschrieben, nicht gebaut (O-007).

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Keine nativen Plugins in 1.0;** nur WASM-Plugins und signierte Skript-Sensoren | Weniger Angriffsfläche; Release früher | Manche Integrationen müssen warten |
| B. Native Plugins in 1.0 mit Windows- und Linux-Sandbox | Mehr Möglichkeiten | Eigener PoC und viel sicherheitskritische Arbeit vor 1.0 |

**Empfehlung: A.** Native Plugins nach 1.0 mit eigenem PoC und ADR.

---

## E-11 Plugins: WASM-Runtime 🟢

**Worum geht es?** Die WASM-Runtime ist die „Laufzeitumgebung“, in der Plugins abgeschottet laufen (O-006).

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. wasmtime im Agent und Collector, wazero im Go-Server** | wasmtime im PoC G getestet, mit eingebauten Grenzen; wazero braucht keinen C-Compiler im Go-Build | Zwei Runtimes zu pflegen; wazero nicht im PoC getestet |
| B. wasmtime überall (Server über Hilfsprozess) | Eine Runtime | Hilfsprozess im Server nötig |
| C. wasmi (Interpreter) | Weniger komplexer Code | Deutlich langsamer |

**Empfehlung: A.** Wichtig: Sicherheitsupdates von wasmtime müssen mit dem Agent-Update zeitnah ausgerollt werden (R-005).

---

## E-12 Plugins: Cache für vorkompilierte Module (R-029) 🟢

**Worum geht es?** Ein Plugin wird vor jedem Lauf übersetzt. Das dauert ca. 30–40 ms. Ein Cache würde das sparen. Der Cache enthält aber direkt ausführbaren Code. Wer ihn manipuliert, umgeht die Sandbox.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Kein Cache in 1.0** | Kein zusätzliches Risiko | ca. 40 ms pro Plugin-Lauf; bei Sensoren im Minutentakt unkritisch |
| B. Cache mit Integritätsschutz | Schneller | Zusätzliche sicherheitskritische Komponente |

**Empfehlung: A.** Nachmessen, wenn Plugins sehr häufig laufen.

---

## E-13 Plugins: Updates ohne neue Freigabe? 🟢

**Worum geht es?** Jede Plugin-Version braucht heute eine lokale Freigabe durch den MSP. Bei häufigen Updates ist das lästig.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Jede neue Version braucht eine Freigabe; Ein-Klick, wenn keine neuen Rechte dazukommen** | MSP behält Kontrolle; bequem | Ein Klick pro Update |
| B. Automatisch freigeben, wenn derselbe Herausgeber und keine neuen Rechte | Bequem | Ein gestohlener Herausgeberschlüssel verteilt sofort Schadcode |
| C. Immer volle Prüfung | Maximal kontrolliert | Umständlich |

**Empfehlung: A.** B optional pro Plugin einschaltbar, standardmäßig aus.

---

## E-14 Datenbank-Benachrichtigungen (R-024) 🟢

**Worum geht es?** Wenn ein neuer Befehl für ein Gerät eingestellt wird, sendet PostgreSQL eine Benachrichtigung (NOTIFY). Darin stehen Mandanten- und Geräte-ID, kein Befehlsinhalt. Jeder, der sich mit der Datenbank verbinden darf, kann diese Benachrichtigungen mitlesen.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Datenbankverbindung nur für Projektrollen erlauben, IDs bleiben** | Einfach; IDs sind keine Geheimnisse | Wer Datenbankzugang hat, sieht, wann Geräte Befehle bekommen |
| B. Nur ein „Weckruf“ ohne IDs; das Gateway fragt alle Sitzungen ab | Keine IDs sichtbar | Viel mehr Datenbanklast bei 10.000 Geräten |

**Empfehlung: A.** Die Datenbank ist im Compose-Setup ohnehin nicht von außen erreichbar.

---

## Punkte, die ich ohne dich nach der Architektur umsetze

Diese Punkte brauchen keine Produktentscheidung. Sie folgen aus den bestehenden ADRs und Sicherheitsregeln. Ich nenne sie, damit du widersprechen kannst.

- **R-025 Geräteuhr:** Der Server misst beim Verbindungsaufbau die Zeitabweichung des Geräts und zeigt im Portal eine Warnung ab 5 Minuten.
- **R-026 GUI prüft den Dienst:** Die Agent-GUI prüft vor jeder Anfrage, dass am anderen Ende der Pipe wirklich der installierte Dienst sitzt.
- **Wartungsjobs der Warteschlange** (abgelaufene Befehle, verwaiste Leases) laufen im Backend als interner, zeitgesteuerter Job. Dafür gibt es keinen externen Cron.
- **Gateway-Speicher:** ca. 100 KiB je Agent-Verbindung. Kleinere Puffer werden in Phase 1 gemessen.
