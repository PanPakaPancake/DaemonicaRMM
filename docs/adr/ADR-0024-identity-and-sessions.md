# ADR-0024: Identity, Anmeldung und Browser-Sitzungen

- Status: Accepted (freigegeben von Timo am 2026-12-07)
- Datum: 2026-12-07 (vorgeschlagen und freigegeben)
- Entscheider: Projektverantwortlicher
- Bezug: ADR-0006, ADR-0022, D-01, D-02, D-06, D-09 bis D-14 (`PHASE1_DECISIONS.md`), M5 im Phase-1-Plan, ASVS 5.0 Kapitel V6/V7

## Kontext

M5 bringt die erste Anmeldung ins Produkt. Die Grundsatzfragen hat Timo in D-01, D-02, D-06 und D-09 bis D-14 entschieden. Dieses ADR beschreibt, wie das technisch umgesetzt wird, und hält die Punkte fest, die über einen einzelnen PR hinaus gelten. Umgesetzt in M5 Teil 1 (Migration `00006_identity.sql`, Pakete `internal/identity`, `internal/httpapi/auth.go`).

## Entscheidung

### Datenmodell

1. **Der MSP ist ein Mandant** (`core.tenants.kind = 'msp'`, höchstens einer je Installation, D-09). Kundenmandanten haben `kind = 'customer'`. Audit-Einträge ohne Kundenbezug (Anmeldung, Einrichtung, Benutzerverwaltung) landen in der Hash-Kette des MSP-Mandanten. Damit braucht es keine zweite, globale Audit-Kette.
2. **Benutzer, Sitzungen und Einmal-Codes sind global** (Schema `iam`, ohne `tenant_id`), weil die Anmeldung vor jedem Tenant-Kontext stattfindet. Schutz: Anwendungsautorisierung, Spaltenrechte (kein `DELETE`, Anmeldename, Kontoart und Token-Hashes nicht änderbar), Prüf-Constraints (MSP-Konten immer mit Rolle und MFA-Pflicht) und Speicherung nur als Hash. RLS greift hier nicht (Restrisiko R-032).
3. **Rechte an Kundenmandanten** (Mitgliedschaften, Techniker-Zuweisungen, D-10/D-11) sind mandantengebunden mit RLS und kommen in M5 Teil 3. Die Anwendung ermittelt die erlaubten Mandanten aus der Anmeldung über eine `sys`-Funktion, die nur IDs liefert (TENANT_CONTEXT.md Abschnitt 5).

### Geheimnisse

| Was | Speicherung |
| --- | --- |
| Passwort | Argon2id im PHC-Format, Parameter mindestens OWASP-Minimum (19 MiB, t=2, p=1); höhere Parameter werden bei der nächsten Anmeldung nachgezogen |
| Sitzungs-, API- und Einmal-Tokens | 256 Zufallsbits mit Präfix `drmm_<art>_`; gespeichert nur SHA-256 (ASVS 6.5.2: bei ≥ 112 Bit zulässig) |
| TOTP-Geheimnis (Teil 2) | AES-256-GCM (`internal/sealed`), an Benutzer und Zweck gebunden (AAD), Schlüssel als Datei mit Rechten 0600, mehrere Schlüssel für Rotation |
| Wiederherstellungscodes (Teil 2) | 125 Zufallsbits, SHA-256 |

### Sitzungen

1. Cookie `__Host-daemonica_session` mit `Secure`, `HttpOnly`, `SameSite=Strict`, `Path=/`. Das Token steht nie im Antworttext.
2. Laufzeiten nach D-02: 30 Minuten Leerlauf, 12 Stunden maximal; beide nach der Datenbankuhr geprüft. Widerruf wirkt sofort, weil jede Anfrage die Sitzung nachschlägt.
3. Zustände: `complete`, `mfa_required`, `mfa_enrollment_required`. Solange nicht `complete`, sind nur die Anmelde- und (ab Teil 2) MFA-Endpunkte erlaubt; alles andere antwortet `403 mfa_required`.
4. Passwortänderung beendet alle anderen Sitzungen des Benutzers.

### CSRF

Verändernde Aufrufe (`POST`, `PUT`, `PATCH`, `DELETE`) unter `/api/v1` werden nur angenommen, wenn

- `Sec-Fetch-Site: same-origin` gesendet wird, oder
- ohne Fetch-Metadaten der `Origin`-Header der konfigurierten Herkunft (`DAEMONICA_PUBLIC_ORIGIN`) entspricht, oder
- weder Fetch-Metadaten noch `Origin` noch ein Sitzungs-Cookie vorliegen (kein Browser, z. B. Skript mit API-Token).

Zusammen mit `SameSite=Strict` braucht es dafür kein zusätzliches CSRF-Token im Client. Grundlage: OWASP CSRF Prevention Cheat Sheet (Fetch Metadata, Origin-Prüfung).

### Schutz gegen Raten (D-12)

- Konto: ab dem 5. Fehlversuch in 15 Minuten 1, 2, 4, 8, 16 Sekunden Wartezeit, ab dem 10. eine Sperre von 15 Minuten. Während einer Sperre wird nicht geprüft und nicht weitergezählt.
- IP: höchstens 10 Versuche je Minute für Anmeldung, Einrichtung und Passwortänderung (im Speicher, je Serverprozess). `X-Forwarded-For` nur von konfigurierten Proxys (`DAEMONICA_TRUSTED_PROXIES`).
- Antworten unterscheiden nie zwischen unbekanntem Namen, falschem Passwort, Sperre oder deaktiviertem Konto. Jeder Fehlerpfad prüft einen Hash, damit auch die Laufzeit nichts verrät.

### Ersteinrichtung (D-06)

Solange kein Benutzer existiert, erzeugt der Server einen Einrichtungscode (256 Bit, 60 Minuten gültig, nur einmal nutzbar), schreibt ihn ins Log und optional in eine Datei (0600) und erneuert ihn nach Ablauf. Mit dem Code legt `POST /auth/setup` in einer Transaktion den MSP-Mandanten und den ersten Plattform-Administrator an. Danach ist die Einrichtung dauerhaft geschlossen; die Datei wird gelöscht. Der Notfallweg über die Kommandozeile (D-06, D-14) folgt in M5 Teil 3.

## Konsequenzen

- Ein Plattform-Administrator kann sich nach der Einrichtung erst voll anmelden, wenn MFA eingerichtet ist (Teil 2).
- Die IP-Begrenzung gilt je Prozess. Mehrere API-Prozesse hinter einem Load Balancer (nicht in Phase 1, ADR-0003) bräuchten eine gemeinsame Begrenzung.
- Neue öffentliche Operationen müssen in `publicOperations` (Vertragstest) und, wenn schreibend, in `api/vacuum-ignore.yaml` mit Begründung eingetragen werden. Beides liegt unter CODEOWNERS. Die Ausnahme für `/auth/setup` und `/auth/login` hat Timo am 2026-12-07 freigegeben.

## Offene Punkte

- Liste geleakter Passwörter (ASVS 6.2.12) ist nicht gebündelt; Herkunft und Lizenz solcher Listen müssen erst geprüft werden. Bis dahin: Mindestlänge 15, Erkennung trivialer Muster, kleine eigene Liste, Kontextwörter.
- Zeitverhalten der Fehlerpfade ist strukturell abgesichert (Test zählt die Hash-Prüfungen), aber nicht gemessen.
