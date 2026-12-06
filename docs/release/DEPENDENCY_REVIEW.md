# Abhängigkeitsprüfung

**Zweck:** Nachweis der Lizenz- und Kostenprüfung vor Aufnahme jeder direkten Abhängigkeit und jedes Build-/Prüfwerkzeugs (CLAUDE.md Abschnitt 9, `ZERO_COST_POLICY.md`). Transitive Abhängigkeiten prüft die CI bei jedem PR automatisch gegen `tools/licenses/allowlist.json` (npm: `tools/licenses/check-npm-licenses.mjs`, Go: go-licenses, Rust: cargo-deny).

**Regel:** Eine neue Abhängigkeit kommt nur mit Eintrag hier ins Repository. Die erlaubten Lizenzen ändert nur ein PR, den der Projektverantwortliche mergt (D-07, CODEOWNERS).

## Erlaubte Lizenzen

0BSD, Apache-2.0, BSD-2-Clause, BSD-3-Clause, BlueOak-1.0.0, CC0-1.0, ISC, MIT, MPL-2.0, Unicode-3.0, Unicode-DFS-2016, Unlicense, Zlib. Alle sind permissiv bzw. (MPL-2.0) dateibezogenes Copyleft mit ausdrücklicher GPL-Kompatibilität und damit mit AGPL-3.0-only kombinierbar.

**Ausnahme je Paket:** `caniuse-lite` (CC-BY-4.0): Browser-Kompatibilitätsdaten, nur zur Build-Zeit über `browserslist`, nicht im ausgelieferten Bundle.

## Stand 2026-12-06 (Phase 1 / M1)

### Server (Go 1.27.4)

| Abhängigkeit | Version | Lizenz | Art | Kosten / Telemetrie |
| --- | --- | --- | --- | --- |
| github.com/go-chi/chi/v5 | v5.5.0 | MIT | Laufzeit (Router, ADR-0004) | kostenlos, keine Telemetrie, keine transitiven Abhängigkeiten |
| github.com/jackc/pgx/v5 | v5.13.0 | MIT | Laufzeit (PostgreSQL-Treiber, ADR-0007; M2) | kostenlos, keine Telemetrie; transitiv: jackc/pgpassfile, jackc/pgservicefile, jackc/puddle/v2 (MIT), golang.org/x/text, golang.org/x/sync (BSD-3-Clause) |
| github.com/pressly/goose/v3 | v3.30.2 | MIT | Laufzeit (Migrationen über `db migrate`, ADR-0007; M2) | kostenlos, keine Telemetrie; transitiv: mfridman/interpolate, go.uber.org/multierr (MIT) |

`go-licenses report` (2026-12-06): alle 10 eingebundenen Module MIT oder BSD-3-Clause.

### Weboberfläche (npm)

Laufzeit (im Bundle): 17 Pakete, davon 16 MIT und 1 Unlicense (`isbot`, transitive Abhängigkeit von TanStack Router).

| Direkte Abhängigkeit | Version | Lizenz | Art |
| --- | --- | --- | --- |
| react, react-dom | 19.3.1 | MIT | Laufzeit (ADR-0005) |
| @tanstack/react-router | 1.171.0 | MIT | Laufzeit (Routing) |
| @tanstack/react-query | 5.108.6 | MIT | Laufzeit (Server State) |
| vite | 8.4.1 | MIT | Build |
| @vitejs/plugin-react | 6.3.1 | MIT | Build |
| typescript | 6.0.3 | Apache-2.0 | Build |
| tailwindcss, @tailwindcss/vite | 4.3.5 | MIT | Build (transitiv `lightningcss`, MPL-2.0, nur Build) |
| vitest, jsdom, @testing-library/react, @testing-library/dom | 5.1.2, 31.0.1, 16.3.3, 10.4.2 | MIT | Test |
| eslint, @eslint/js, typescript-eslint, eslint-plugin-react-hooks, globals | 10.16.0, 10.0.1, 8.74.0, 7.1.1, 17.15.0 | MIT | Prüfung |
| prettier | 3.10.2 | MIT | Prüfung |
| @types/react, @types/react-dom | 19.3.3, 19.3.0 | MIT | Build (Typen) |

Insgesamt 242 Pakete inklusive Build und Test; Lizenzverteilung: MIT 193, Apache-2.0 18, ISC 11, BSD-2-Clause 8, BlueOak-1.0.0 4, BSD-3-Clause 3, MPL-2.0 2, 0BSD 1, Unlicense 1, CC-BY-4.0 1 (Ausnahme oben). Keine Install-Skripte in der CI (`npm ci --ignore-scripts`).

shadcn/ui, Base UI, Zustand, React Hook Form und Zod (ADR-0005) kommen erst mit M5/M6 dazu und werden dann hier geprüft.

### Agent (Rust 1.97.0)

Noch keine externen Crates.

### Prüfwerkzeuge in der CI (D-04)

| Werkzeug | Version | Lizenz | Zweck | Bezug |
| --- | --- | --- | --- | --- |
| staticcheck | v0.8.2 | MIT | Go-Linter | `go install`, Prüfsumme über Go-Modul-Proxy |
| gosec | v2.30.0 | Apache-2.0 | Go-SAST | `go install` |
| govulncheck (golang.org/x/vuln) | v1.10.0 | BSD-3-Clause | bekannte Schwachstellen Go | `go install` |
| go-licenses | v2.0.1 | Apache-2.0 | Lizenzprüfung Go | `go install` |
| sqlc | v1.31.1 | MIT | Codegenerator für Datenbankabfragen (ADR-0007); erzeugter Code hat keine Laufzeitabhängigkeit außer pgx | `go install` |
| PostgreSQL (Container `postgres:18.7`) | 18.7 | PostgreSQL License | Wegwerf-Datenbank für Integrationstests in der CI | Docker Hub (offizielles Image) |
| cargo-deny | 0.22.3 | MIT OR Apache-2.0 | Lizenzen, Herkunft, RustSec Rust | Release-Binary, SHA-256 gepinnt |
| gitleaks | 8.30.1 | MIT | Geheimnisse in der Git-Historie | Release-Binary, SHA-256 gepinnt |
| OSV-Scanner | 2.7.1 | Apache-2.0 | bekannte Schwachstellen aller Lockfiles | Release-Binary, SHA-256 gepinnt |
| GitHub CodeQL | codeql-action v4.39.5 | proprietär, für öffentliche Repos kostenlos | zusätzliche Codeanalyse; kein Gate hängt allein davon ab | GitHub-Dienst |
| actions/checkout, setup-go, setup-node | v7.0.1, v7.1.0, v7.2.0 | MIT | CI-Grundlage | auf Commit-SHA gepinnt |

**Externe Verbindungen der CI:** Go-Modul-Proxy, npm-Registry, crates.io, vuln.go.dev, api.osv.dev, RustSec-Advisory-Datenbank (GitHub), GitHub-Releases. Nur zur Build-/Prüfzeit; das Produkt selbst baut keine Verbindung auf.
