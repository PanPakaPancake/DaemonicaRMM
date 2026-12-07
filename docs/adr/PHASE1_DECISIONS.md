# Offene Entscheidungen für Phase 1

**Stand:** 2026-12-07. D-01 bis D-08 am 2026-12-06, D-09 bis D-14 (vor M5) am 2026-12-07 von Timo entschieden: jeweils alle Empfehlungen übernommen (✅ in der Tabelle). Die Abschnitte unten zeigen die ursprünglichen Optionen; D-09 bis D-14 mit Begründung im Anhang.
**Für:** Timo
**Bezug:** `docs/product/PHASE1_PLAN.md`, `docs/adr/OPEN_DECISIONS.md`, `docs/security/SECURITY_BASELINE.md`

Pro Punkt: worum es geht, Optionen, meine Empfehlung und wann ich die Antwort brauche. Nichts davon wurde ohne deine Entscheidung umgesetzt. Sicherheitsrelevante Punkte bekommen nach deiner Entscheidung einen Eintrag in den ADRs bzw. in `OPEN_DECISIONS.md`.

**Dringlichkeit:** 🔴 vor M1–M3 · 🟠 vor M5/M7 · 🟢 später

## Übersicht

| Nr. | Thema | Dringlichkeit | Empfehlung in einem Satz |
| --- | --- | --- | --- |
| D-01 | Anmeldung und MFA-Verfahren | ✅ | **Entschieden 2026-12-06: Lokale Konten, MFA Pflicht für MSP-Konten, Passkeys + TOTP; OIDC später als Option.** |
| D-02 | Laufzeiten von Sitzungen und Tokens (O-008) | ✅ | **Entschieden 2026-12-06: Browser 30 min Leerlauf / 12 h maximal, Access Token 15 min, API-Tokens max. 1 Jahr (Standard 90 Tage), erneute MFA vor kritischen Aktionen nach 15 min.** |
| D-03 | OpenAPI-Version und Generatoren (O-009) | ✅ | **Entschieden 2026-12-06: OpenAPI 3.1 mit gepinnten Generatoren; Wechsel auf 3.2, sobald unterstützt.** |
| D-04 | Sicherheitswerkzeuge in der CI | ✅ | **Entschieden 2026-12-06: Freie Sicherheitswerkzeuge Pflicht; CodeQL zusätzlich, kein Release hängt davon ab.** |
| D-05 | Ablage des Root-Schlüssels der internen CA | ✅ | **Entschieden 2026-12-06: Root-Schlüssel bei der Einrichtung verschlüsselt exportiert und vom Server gelöscht; Intermediate verschlüsselt auf dem Server.** |
| D-06 | Erster Administrator bei der Installation | ✅ | **Entschieden 2026-12-06: Einmaliger Einrichtungscode (Log + Datei, 60 min), Kommandozeile als Notfallweg.** |
| D-07 | Wer mergt Produktcode? | ✅ | **Entschieden 2026-12-06: Claude mergt Routine-PRs bei grüner CI; Timo mergt sicherheitskritische Pfade (CODEOWNERS) und Meilenstein-Abschlüsse.** |
| D-08 | Beiträge von außen: DCO oder CLA (O-019) | ✅ | **Entschieden 2026-12-06: DCO, keine CLA; CONTRIBUTING.md.** |
| D-09 | Wie viele MSPs pro Installation? | ✅ | **Entschieden 2026-12-07: Eine Installation gehört genau einem MSP.** |
| D-10 | Feste oder eigene Rollen? | ✅ | **Entschieden 2026-12-07: Feste Rollen in 1.0 (Plattform-Admin, MSP-Admin, Techniker, Techniker nur lesen, Kunden-Admin, Kunden-Benutzer), intern aus Einzelrechten; eigene Rollen später.** |
| D-11 | Welche Kunden sieht ein Techniker? | ✅ | **Entschieden 2026-12-07: Nur zugewiesene Kunden; MSP-Admin und Plattform-Admin sehen alle.** |
| D-12 | Was passiert bei falschen Passwörtern? | ✅ | **Entschieden 2026-12-07: Ab dem 5. Fehlversuch wachsende Wartezeit, nach 10 in 15 min Sperre für 15 min, zusätzlich Grenze je IP; keine Dauersperre; Admin kann entsperren; alles im Audit-Log.** |
| D-13 | Passwortregeln | ✅ | **Entschieden 2026-12-07: Mindestens 15, höchstens 256 Zeichen, keine Zeichenklassen-Pflicht, kein Zwangswechsel, Abgleich mit eingebauter Liste ohne Internetabfrage; Argon2id.** |
| D-14 | Passwort oder MFA vergessen | ✅ | **Entschieden 2026-12-07: In 1.0 nur über einen Admin (Einmal-Link 24 h, MFA bleibt), MFA-Reset als eigene Aktion mit frischer MFA, 10 Wiederherstellungscodes, Notfallweg per Kommandozeile; Selbstbedienung per E-Mail später optional.** |

---

## D-01 Anmeldung und MFA-Verfahren 🟠

**Worum geht es?** Wie melden sich Techniker und Kunden am Portal an? Die Baseline verlangt MFA für privilegierte Konten. Offen ist, welche Verfahren es gibt und ob Firmen-SSO (z. B. Microsoft Entra ID, Keycloak) schon in 1.0 nötig ist.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Lokale Konten; MFA Pflicht für alle MSP-Konten, für Kundenkonten einschaltbar; Passkeys (WebAuthn) und TOTP-App; SSO über OIDC als spätere Option** | Funktioniert ohne fremden Dienst; Passkeys sind phishing-resistent; TOTP geht mit jeder App | Ein weiteres Passwort für Techniker, bis SSO kommt |
| B. Wie A, aber OIDC-SSO schon in 1.0 | Firmen mit Entra/Keycloak bequem | Mehr Angriffsfläche und Testaufwand in Phase 1; verzögert das Fundament |
| C. Nur TOTP | Einfachste Umsetzung | Nicht phishing-resistent |

SMS und E-Mail-Codes schlage ich nicht vor: SMS kostet Geld (Zero-Cost-Policy) und beide sind leicht abzufangen.

**Empfehlung: A.** OIDC kommt als optionaler Anbieter in 1.x, standardmäßig aus.

**Wann:** vor M5.

---

## D-02 Laufzeiten von Sitzungen und Tokens (O-008) 🟠

**Worum geht es?** Wie lange bleibt man angemeldet, und wie lange gelten Tokens? Kurz ist sicherer, lang ist bequemer. Weil unsere Access Tokens „opaque“ sind (der Server schlägt sie bei jedem Aufruf nach), wirkt ein Widerruf ohnehin sofort.

| Wert | Option A (streng) | **Option B (ausgewogen)** | Option C (bequem) |
| --- | --- | --- | --- |
| Browser: Abmeldung bei Inaktivität | 15 min | **30 min** | 8 h |
| Browser: Abmeldung spätestens nach | 8 h | **12 h** | 7 Tage |
| Access Token (Service Accounts) | 5 min | **15 min** | 60 min |
| Persönliche API-Tokens, maximale Laufzeit | 90 Tage | **1 Jahr** (Standard 90 Tage) | unbegrenzt |
| Neue MFA-Abfrage vor kritischen Aktionen (Rollen ändern, Gerät löschen, Fernsteuerung) | immer | **wenn die letzte MFA > 15 min her ist** | nie |

Für alle Optionen gilt: MSP darf die Werte innerhalb fester Grenzen ändern; Widerruf wirkt sofort; laufende, autorisierte Jobs werden durch normalen Sitzungsablauf nicht abgebrochen (R-014).

**Empfehlung: B.**

**Wann:** vor M5.

---

## D-03 OpenAPI-Version und Generatoren (O-009) 🔴

**Worum geht es?** Die REST-Schnittstellen beschreiben wir in einer OpenAPI-Datei. Aus ihr erzeugen Werkzeuge automatisch den Go-Servercode und den TypeScript-Client. Unsere Doku nennt OpenAPI 3.2 als Ziel, aber nur, wenn die Werkzeuge es unterstützen. Die gängigen freien Generatoren für Go und TypeScript sind auf 3.0/3.1 ausgelegt; ob sie 3.2 vollständig können, prüfe ich vor dem Pinnen.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Mit 3.1 starten, Versionen pinnen, auf 3.2 wechseln, sobald Go- und TS-Generator es unterstützen** | Bewährte Werkzeuge; Wechsel 3.1 → 3.2 ist klein | Später ein Umstellungs-PR |
| B. Sofort 3.2, notfalls eigene Anpassungen am Generator | Gleich auf dem Zielstand | Risiko unfertiger Werkzeuge, mehr Eigenbau |
| C. Typen von Hand pflegen | Keine Generatoren | Widerspricht CLAUDE.md („keine manuell duplizierten API-Typen“). **Nicht empfohlen.** |

**Empfehlung: A.**

**Wann:** vor M3.

---

## D-04 Sicherheitswerkzeuge in der CI 🔴

**Worum geht es?** Jeder PR soll automatisch auf Schwachstellen, verwundbare Abhängigkeiten, eingecheckte Geheimnisse und unerlaubte Lizenzen geprüft werden (Security Gates 3 und 4). Die Frage ist, ob wir nur Open-Source-Werkzeuge nehmen oder auch GitHub CodeQL. CodeQL ist für öffentliche Repos kostenlos, aber kein Open Source und an GitHub gebunden.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Pflicht: freie Werkzeuge** (z. B. govulncheck, gosec, cargo-audit, cargo-deny, gitleaks, OSV-Scanner, ESLint-Sicherheitsregeln, Lizenzprüfung); **zusätzlich CodeQL**, solange kostenlos, aber kein Release hängt davon ab | Gute Abdeckung; Projekt bleibt ohne CodeQL voll prüfbar | Etwas mehr CI-Laufzeit |
| B. Nur freie Werkzeuge | Keine Bindung an GitHub-Dienst | Etwas weniger Tiefe bei der Codeanalyse |
| C. Nur CodeQL + GitHub-Dependabot | Wenig Pflege | Abhängigkeit von GitHub-Konditionen (R-018), keine Lizenzprüfung |

Die genauen Werkzeuge und Versionen prüfe ich vor der Aufnahme auf Lizenz und Kosten (CLAUDE.md Abschnitt 9).

**Empfehlung: A.**

**Wann:** vor M1.

---

## D-05 Ablage des Root-Schlüssels der internen CA 🟠

**Worum geht es?** Die interne CA stellt die Gerätezertifikate aus. Sie hat einen Root-Schlüssel (oberste Vertrauensstufe) und einen Intermediate-Schlüssel (stellt täglich Zertifikate aus). Wer den Root-Schlüssel stiehlt, kann sich als beliebiges Gerät oder als Server ausgeben (R-007). Die Baseline sagt: Root „möglichst offline“.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Root wird bei der Einrichtung erzeugt, mit einer Passphrase verschlüsselt exportiert (Datei zum Herunterladen) und danach vom Server gelöscht; Intermediate bleibt verschlüsselt auf dem Server** | Ein gehackter Server verrät den Root nicht; Intermediate kann bei Kompromittierung ersetzt werden | MSP muss die Root-Datei sicher aufbewahren; für einen neuen Intermediate (z. B. alle 2–3 Jahre) braucht er sie wieder |
| B. Root bleibt verschlüsselt auf dem Server | Bequem, nichts aufzubewahren | Bei einem Servereinbruch sind Root und Intermediate gleichzeitig gefährdet |
| C. Wahl bei der Einrichtung, A als Standard | Flexibel | Mehr Varianten zu testen |

**Empfehlung: A.** Externe PKI-Anbieter bleiben als optionaler Weg möglich (Baseline Abschnitt 4).

**Wann:** vor M7.

---

## D-06 Erster Administrator bei der Installation 🟠

**Worum geht es?** Nach der Installation gibt es noch kein Konto. Wer zuerst die Einrichtungsseite aufruft, darf den ersten Administrator anlegen. Steht der Server schon im Internet, könnte ein Fremder schneller sein.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Einmaliger Einrichtungscode**, beim ersten Start erzeugt, im Server-Log und in einer Datei auf dem Host, 60 Minuten gültig; Einrichtung nur mit diesem Code | Fremde können die Einrichtung nicht übernehmen; einfach für Sysadmins (`docker compose logs`) | Ein Schritt mehr |
| B. Administrator per Kommandozeile anlegen (`docker compose exec … create-admin`) | Ganz ohne offene Einrichtungsseite | Weniger geführt |
| C. Erster Aufruf gewinnt | Am einfachsten | Übernahme durch Fremde möglich. **Nicht empfohlen.** |

**Empfehlung: A**, B zusätzlich als Notfallweg.

**Wann:** vor M5.

---

## D-07 Wer mergt Produktcode? 🔴

**Worum geht es?** Bisher gilt: Doku- und Prototyp-PRs darf ich bei grünen Tests selbst mergen; PRs mit Sicherheitsentscheidungen mergst du. In Phase 1 entsteht erstmals Produktcode, und viel davon ist sicherheitskritisch. Gleichzeitig sollst du nicht jeden Go-Code-PR selbst lesen müssen (siehe R-030).

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. Ich merge bei grüner CI; du mergst PRs, die sicherheitskritische Bereiche ändern** (Migrationen mit RLS/Rollen, Anmeldung/Sitzungen/Tokens, Kryptografie/PKI, Agent-Gateway, CI-Sicherheitsprüfungen) **und jeden Meilenstein-Abschluss**. Vor deinem Merge bekommst du eine Zusammenfassung in einfachen Worten und einen automatischen Code-Review-Bericht | Tempo bei Routine, Kontrolle beim Kritischen | Du bekommst regelmäßig Merge-Anfragen |
| B. Du mergst alle Produktcode-PRs | Volle Kontrolle | Viele PRs warten auf dich |
| C. Ich merge alles bei grüner CI | Schnell | Keine menschliche Freigabe für Sicherheitscode; widerspricht CLAUDE.md Abschnitt 4 |

**Empfehlung: A.** Welche Pfade als „sicherheitskritisch“ gelten, lege ich in einer `CODEOWNERS`-Datei fest, damit es nachvollziehbar ist.

**Wann:** vor M1.

---

## D-08 Beiträge von außen: DCO oder CLA (O-019) 🟢

**Worum geht es?** Das Repo ist öffentlich. Bevor Fremde Code beitragen, muss klar sein, unter welchen Bedingungen.

| Option | Vorteile | Nachteile |
| --- | --- | --- |
| **A. DCO**: Jeder Commit trägt `Signed-off-by:`; Beitrag steht unter AGPL-3.0-only | Üblich, einfach, kein Vertrag | Spätere Lizenzänderung bräuchte Zustimmung aller Beitragenden |
| B. CLA: Beitragende räumen dir weitergehende Rechte ein | Lizenz später änderbar (z. B. Doppellizenz) | Schreckt Beitragende ab; braucht ein Werkzeug zum Unterschreiben |
| C. Vorerst keine Beiträge von außen | Kein Aufwand jetzt | Muss später trotzdem entschieden werden |

**Empfehlung: A**, mit einer kurzen `CONTRIBUTING.md`.

**Wann:** bevor externe PRs angenommen werden.

---

## Anhang: D-09 bis D-14 (vor M5, entschieden 2026-12-07)

Timo hat am 2026-12-07 per Entscheidungskarte „Alle Empfehlungen übernehmen“ gewählt. Umsetzung: ADR-0024 (Accepted 2026-12-07) und M5.

| Nr. | Optionen | Gewählt (Empfehlung) | Begründung |
| --- | --- | --- | --- |
| D-09 | A: eine Installation = ein MSP · B: mehrere MSPs je Installation | A | Eine Trennungsebene weniger; passt zu „self-hosted first“; das Modell verbaut B nicht |
| D-10 | A: feste Rollen · B: eigene Rollen schon in 1.0 | A | Jede Rolle mit eigenen Negativtests prüfbar; intern Einzelrechte, eigene Rollen später ohne Umbau |
| D-11 | A: Techniker nur zugewiesene Kunden · B: alle Kunden | A | Geringste Rechte; ein gekapertes Technikerkonto erreicht nicht alle Kunden |
| D-12 | A: Verzögerung + 15-min-Sperre + IP-Grenze · B: Dauersperre bis Admin | A | Raten praktisch unmöglich, absichtliches Aussperren bleibt kurz |
| D-13 | A: ≥ 15 Zeichen + eingebaute Liste · B: ≥ 12 Zeichen · C: zusätzlich Online-Prüfung (aus) | A | Empfehlung von OWASP ASVS 5.0 (6.2.1); keine Verbindung nach außen; C später als optionale Integration |
| D-14 | A: Reset nur über Admin, MFA bleibt · B: sofort Selbstbedienung per E-Mail | A | Funktioniert ohne Mailserver; E-Mail ist ein schwacher Kanal (ASVS 6.3.6) |

Ausführliche Fassung mit allen Vor- und Nachteilen: Entscheidungsvorlage vom 2026-12-07 (Projektdatei `phase1/M5_ENTSCHEIDUNGEN.md`).
