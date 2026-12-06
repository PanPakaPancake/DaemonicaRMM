# CI-Pipeline

**Stand:** 2026-12-06 (Phase 1 / M3)
**Bezug:** `docs/security/SECURITY_GATES.md` (Gate 3 und 4), D-04 und D-07 in `docs/adr/PHASE1_DECISIONS.md`, ADR-0018

Jeder PR und jeder Push auf `main` startet `.github/workflows/ci.yml`. Ein PR ist nur mergebar, wenn alle Jobs grün sind. Prüfungen werden nie abgeschwächt, um einen Build grün zu bekommen (CLAUDE.md Abschnitt 4).

| Job | Prüft | Schlägt fehl bei |
| --- | --- | --- |
| Server (Go) | gofmt, `go mod tidy`, go vet, staticcheck, sqlc-Code aktuell, API-Code aktuell (oapi-codegen, ab M3), Tests mit Race-Detector inklusive Datenbank-Integrationstests gegen PostgreSQL 18 (ab M2: Mandantentrennung, Schema-Schutzprüfung, Migrationen), gosec, govulncheck, go-licenses | Formatfehler, Linterbefund, Testfehler, SAST-Befund, bekannter Schwachstelle, unerlaubter Lizenz |
| Weboberfläche | Prettier, API-Typen aktuell (openapi-typescript, ab M3), ESLint (inkl. Verbot von `eval`, `innerHTML`, `dangerouslySetInnerHTML`), Typprüfung, Tests, Build, keine externen Ressourcen im Build, Lizenzen, `npm audit` (ab „high“) | wie oben, zusätzlich bei extern geladenen Skripten/Fonts/Stylesheets |
| API-Verträge (ab M3) | Selbsttest (absichtlich inkompatible Änderung muss erkannt werden), vacuum-Lint mit OWASP-Regeln, buf lint/format, oasdiff und buf breaking gegen den Basis-Commit; Details `docs/architecture/API_CONVENTIONS.md` | Lint-Fehler, inkompatible Vertragsänderung, wirkungslose Prüfung |
| Agent (Rust) | rustfmt, clippy (`-D warnings`, kein `unsafe`, kein `unwrap`/`expect`/`panic`), Tests, cargo-deny (Lizenzen, Herkunft, RustSec) | wie oben, zusätzlich bei Crates aus unbekannten Quellen |
| Prüfwerkzeuge | Selbsttests der Lizenz- und Ressourcenprüfung (mit Negativtests), Lizenzlisten synchron | Fehler in den Prüfwerkzeugen selbst, abweichende Lizenzlisten |
| Geheimnisse | gitleaks über die gesamte Git-Historie | jedes gefundene Geheimnis |
| Abhängigkeiten | OSV-Scanner über `server/go.mod`, `web/package-lock.json`, `agent/Cargo.lock` | bekannte Schwachstelle |
| DCO | `Signed-off-by` je Commit, nur bei PRs aus Forks (D-08) | fehlende oder nicht zum Autor passende Zeile |

Zusätzlich läuft `.github/workflows/codeql.yml` (CodeQL für Go, TypeScript, Rust und Workflows; wöchentlich und bei PRs). Es ist eine Ergänzung, kein Pflicht-Gate (D-04).

## Datenbanktests

Der Go-Job startet einen PostgreSQL-Container nur für die Tests. Jeder Test legt eine eigene Wegwerf-Datenbank an, führt Bootstrap und Migrationen aus und löscht sie danach. In der CI ist `DAEMONICA_TEST_REQUIRE_DB=1` gesetzt: Fehlt die Datenbank, schlagen die Tests fehl, statt still übersprungen zu werden. Lokal: siehe `server/README.md`.

## Fehlalarme von gitleaks

Bestätigte Fehlalarme stehen einzeln (Commit, Datei, Regel, Zeile) mit Begründung in `.gitleaksignore`. Die Regeln selbst werden nicht abgeschwächt. Erster Eintrag (M3): ein harmloser Idempotency-Key-Testwert, der in der Historie bleibt, weil nicht force-gepusht wird.

## Lieferkette der CI

- Alle GitHub-Actions sind auf einen Commit-SHA gepinnt.
- Heruntergeladene Werkzeuge (gitleaks, OSV-Scanner, cargo-deny) werden per SHA-256 geprüft; `go install` mit fester Version prüft über die Go-Prüfsummendatenbank.
- Alle Workflows laufen nur mit `contents: read`; CodeQL zusätzlich mit `security-events: write`. Keine Secrets.
- `npm ci --ignore-scripts`: Install-Skripte von Paketen laufen in der CI nicht.

## Nachweis der Gates (Negativtests, 2026-12-06, lokal)

| Gate | Test | Ergebnis |
| --- | --- | --- |
| Geheimnisse | Commit mit einem AWS-Schlüssel im Format echter Zugangsdaten in einer Wegwerf-Kopie des Repos, `gitleaks git` | 2 Funde, Exit-Code 1 ✅ |
| Lizenz npm | Fixtures mit `SSPL-1.0`, proprietärer und fehlender Lizenz (`tools/licenses/check-npm-licenses.test.mjs`, läuft in jeder CI) | alle drei erkannt ✅ |
| Lizenz Go | go-licenses mit Erlaubnisliste ohne MIT gegen `chi` (MIT) | „Not allowed license 'MIT'“, Exit-Code 1 ✅ |
| Lizenz Rust | cargo-deny mit Liste ohne AGPL-3.0-only gegen den eigenen Crate | „rejected: license is not explicitly allowed“, Exit-Code 4 ✅ |
| Externe Ressourcen | Fixtures mit CDN-Skript, externem Font und Stylesheet (`tools/web/*.test.mjs`, läuft in jeder CI) | alle erkannt ✅ |
| SAST Go | Testdatei mit `exec.Command("sh","-c", eingabe)` und MD5, gosec | G204, G401, G501, Exit-Code 1 ✅ |
| Inkompatible API-Änderung (M3) | Pfad `/version` aus einer Kopie von `api/openapi.yaml` entfernt, `oasdiff breaking --fail-on ERR`; Feldnummer in `agent.proto` geändert, `buf breaking` (läuft als Selbsttest in jeder CI) | beide erkannt ✅ |
| Vertragsprüfung Server (M3) | Handler liefert `{"api":"v9"}` statt `v1`, Contract-Test | „value must be 'v1'“, Test rot ✅ |
| XSS-Regeln Web | Testdatei mit `dangerouslySetInnerHTML`, `innerHTML =` und `eval`, ESLint | 3 Fehler ✅ |

Die Testdateien der lokalen Negativtests sind nicht eingecheckt.

## Lokal nicht ausgeführt (NOT RUN)

- **govulncheck und OSV-Scanner:** Die Schwachstellen-Datenbanken (vuln.go.dev, api.osv.dev) sind aus der Entwicklungsumgebung nicht erreichbar. Beide laufen erst in der GitHub-CI.
- **npm audit:** nur in der CI.
- **CodeQL:** nur in der CI.
- **DCO-Prüfung:** greift nur bei PRs aus Forks; mit einem Fork-PR noch nicht praktisch getestet.

## Bekannte Einschränkung

govulncheck v1.10.0 kann Quellcode mit Go 1.27 nicht laden (Typfehler in der Standardbibliothek). Deshalb prüft die CI das gebaute Server-Binary (`-mode=binary`). Das deckt alle eingebundenen Module und die Go-Version ab, ist aber weniger genau bei der Frage, ob eine verwundbare Funktion wirklich aufgerufen wird. Wechsel zurück auf Quellcode-Modus, sobald eine neue govulncheck-Version Go 1.27 unterstützt.
