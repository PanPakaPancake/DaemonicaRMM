# API-Konventionen

**Stand:** 2026-12-06 (Phase 1 / M3)
**Bezug:** `API_CONTRACTS.md`, ADR-0005, D-03 in `docs/adr/PHASE1_DECISIONS.md`, `TENANT_CONTEXT.md`

Diese Regeln gelten für jede neue oder geänderte Schnittstelle. Maßgeblich sind die Vertragsdateien:

| Vertrag | Datei | Erzeugter Code |
| --- | --- | --- |
| REST (Browser, API-Clients) | `api/openapi.yaml` (OpenAPI 3.1.0) | Go: `server/internal/api/apigen/api.gen.go` (oapi-codegen v2.9.0), TypeScript: `web/src/api/schema.gen.ts` (openapi-typescript 7.13.0) |
| Agent ↔ Server | `proto/daemonica/agent/v1/agent.proto` | ab M7 (Go und Rust) |

Erzeugte Dateien werden nie von Hand geändert. Nach einer Vertragsänderung:

```sh
cd server && go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config oapi-codegen.yaml ../api/openapi.yaml
cd web && npm run api:generate
tools/api/check-contracts.sh origin/main   # Lint + Kompatibilität (braucht vacuum, oasdiff, buf)
```

Die CI erzeugt beide Dateien neu und schlägt fehl, wenn sie vom eingecheckten Stand abweichen.

## 1. REST

### Pfade und Versionen

- Basis-Pfad `/api/v1`. Innerhalb von v1 sind nur **kompatible** Änderungen erlaubt: neue Pfade, neue optionale Parameter, neue optionale Antwortfelder.
- Inkompatibel (und daher nur in `/api/v2`): Pfad oder Methode entfernen, Pflichtparameter hinzufügen, Feld entfernen oder umbenennen, Typ ändern, Wertebereich einschränken. `oasdiff breaking` weist solche Änderungen in jedem PR zurück.
- Feldnamen in `snake_case`, Pfade in Kleinbuchstaben mit Bindestrich, Ressourcen im Plural (`/devices/{device_id}`).
- Jede Operation hat eine `operationId` (camelCase). Daraus entstehen die Namen im Go- und TypeScript-Code.

### Anmeldung ist Standard

- Global gilt `security: session | bearer`. Eine Operation ohne Anmeldung muss `security: []` setzen **und** in `publicOperations` in `server/internal/httpapi/contract_test.go` stehen. Der Test schlägt sonst fehl. Jede Erweiterung dieser Liste ist eine Sicherheitsentscheidung im Review.
- Bis M5 gibt es keine Anmeldung. Der Server lehnt deshalb jede geschützte Operation mit 401 ab (fail closed).

### Prüfung jeder Anfrage gegen den Vertrag

Vor jedem Handler prüft der Server die Anfrage gegen `api/openapi.yaml` (kin-openapi): Pfad-, Query- und Header-Parameter, Content-Type, Körper (inklusive `additionalProperties: false`) und Sicherheitsanforderung. Ungültige Anfragen enden mit 400. Daraus folgt für Verträge:

- Objekte in Anfragekörpern setzen `additionalProperties: false`. Ein Feld `tenant_id` im Körper wird so gar nicht erst angenommen, wo es nicht vorgesehen ist.
- Strings haben `maxLength`, Zahlen `minimum`/`maximum`, Listen `maxItems`. vacuum (OWASP-Regeln) meldet fehlende Grenzen.
- Eine `tenant_id` aus Pfad, Query oder Körper ist **nie** Grundlage einer Berechtigung. Der Mandantenkontext kommt ausschließlich aus der Anmeldung (CLAUDE.md Abschnitt 3); eine angegebene ID wird gegen die erlaubten Mandanten geprüft und läuft zusätzlich unter RLS.

### Fehler (RFC 9457)

Jede Antwort mit Status ≥ 400 ist `application/problem+json` mit dem Schema `Problem`. Jede Operation hat eine `default`-Antwort mit diesem Schema (Test `TestErrorResponsesUseProblemJSON`).

| Feld | Bedeutung |
| --- | --- |
| `type`, `title`, `status` | wie RFC 9457; `type` vorerst immer `about:blank` |
| `code` | stabiler, maschinenlesbarer Code (`not_found`, `method_not_allowed`, `invalid_request`, `unauthenticated`, `payload_too_large`, `internal_error`); neue Codes nur ergänzen, nie umbenennen |
| `request_id` | serverseitig erzeugte ID, gleich dem Header `X-Request-Id`; eine vom Client gesendete ID wird ignoriert |
| `errors` | bei `invalid_request`: Liste mit `field` (z. B. `query:limit`, `header:Idempotency-Key`, `body`) und kurzer Begründung |

Fehlerantworten wiederholen **nie** vom Client gesendete Werte (keine Reflexion von Eingaben, keine Geheimnisse in Antworten). Bei Schemafehlern nennt die Antwort nur die verletzte Regel (z. B. `Regel verletzt: maximum`). Interne Fehler (500) enthalten keine Details; diese stehen nur im Serverlog unter derselben Request-ID.

### Listen und Seiten

- Parameter `limit` (1–200, Standard 50) und `cursor` (aus `next_cursor` der vorigen Antwort), beide über `components/parameters`.
- Antwort: `{"items": [...], "page": {"next_cursor": "…" | null}}`.
- Cursor sind für Clients undurchsichtig (base64url, höchstens 512 Zeichen) und werden mit `server/internal/api/paging` erzeugt und gelesen. Sie sind **nicht signiert** und verleihen keine Rechte: Jede Seite wird mit dem Mandantenkontext der Anmeldung und unter RLS abgefragt. Ein Cursor darf keine Geheimnisse und keine Mandanten-IDs enthalten.
- Keine Offset-Seiten (teuer bei großen Tabellen, instabil bei Änderungen).

### Idempotenz

- Schreibende Aufrufe, die etwas anlegen oder einen Auftrag auslösen, akzeptieren den Header `Idempotency-Key` (16–128 Zeichen, `[A-Za-z0-9_.:-]`), über `components/parameters/IdempotencyKey`.
- Format und Länge prüft der Vertragsvalidator. Speicherung und Wiederholung des ursprünglichen Ergebnisses (je Mandant, Benutzer und Operation, mit Prüfsumme des Körpers) kommen mit dem ersten schreibenden Endpunkt in M5, weil dafür die angemeldete Identität gebraucht wird. Interne Jobs haben schon seit M4 einen Idempotenzschlüssel (`AUDIT_JOBS_OUTBOX.md`).

### Grenzen

- Anfragekörper höchstens 1 MiB (Antwort 413 `payload_too_large`); größere Uploads bekommen eigene Endpunkte mit eigenem Limit.
- Rate Limiting und die Header `RateLimit`/`RateLimit-Policy` kommen mit M5. Bis dahin meldet vacuum das als Warnung (siehe `PHASE1_PLAN.md`, M5).

## 2. Protobuf (Agent)

- Paket `daemonica.agent.v1`. Beide Transporte (gRPC und WebSocket-Fallback) übertragen dieselben Nachrichten (CLAUDE.md Abschnitt 2).
- `buf lint` mit Regelsatz `STANDARD`; begründete Ausnahmen in `proto/buf.yaml`.
- `buf breaking` mit `WIRE_JSON`: Feldnummern, Typen und JSON-Namen bleiben stabil. Ein entferntes Feld wird mit `reserved` (Nummer und Name) gesperrt.
- Inkompatible Änderungen nur in einem neuen Paket `daemonica.agent.v2`; der Server unterstützt dann beide Versionen, bis alle Agents aktualisiert sind.
- Felder wie `tenant_id` oder `claimed_device_id` in Agent-Nachrichten sind nur informativ. Identität und Mandant leitet der Server ausschließlich aus dem Client-Zertifikat ab.

## 3. Prüfungen in der CI

| Prüfung | Werkzeug | Ort |
| --- | --- | --- |
| Lint OpenAPI (inkl. OWASP API Security) | vacuum 0.43.0, `api/vacuum-ruleset.yaml` | Job „API-Verträge“ |
| Inkompatible REST-Änderung gegenüber dem Basis-Commit | oasdiff 1.42.0 (`breaking --fail-on ERR`) | Job „API-Verträge“ |
| Lint und Format Protobuf | buf 1.76.0 | Job „API-Verträge“ |
| Inkompatible Protobuf-Änderung | `buf breaking` gegen den Basis-Commit | Job „API-Verträge“ |
| Selbsttest: absichtlich inkompatible Änderung wird erkannt | `tools/api/check-contracts.sh` | Job „API-Verträge“ |
| Erzeugter Go- und TypeScript-Code aktuell | oapi-codegen, openapi-typescript | Jobs „Server“ und „Weboberfläche“ |
| Antworten des echten Servers entsprechen dem Vertrag | `server/internal/httpapi/contract_test.go` | Job „Server“ |
| Validator lehnt ungültige Anfragen ab, fail closed bei Anmeldung | `server/internal/httpapi/validator_test.go` | Job „Server“ |

## Anmeldung und CSRF (ab M5)

- Browser melden sich über `POST /auth/login` an und erhalten das Cookie `__Host-daemonica_session` (HttpOnly, Secure, SameSite=Strict). Das Token steht nie im Antworttext.
- Verändernde Aufrufe aus dem Browser müssen von derselben Herkunft kommen (`Sec-Fetch-Site: same-origin` oder passender `Origin`), sonst `403 cross_site_request`. Ein zusätzliches CSRF-Token braucht der Client nicht.
- Solange eine Sitzung auf MFA wartet (`state` ≠ `complete`), antworten alle anderen Operationen mit `403 mfa_required`.
- Fehlercodes der Anmeldung: `invalid_credentials` (immer gleich, egal ob Name unbekannt, Passwort falsch oder Konto gesperrt), `password_policy` (422, mit Feldfehlern), `setup_code_invalid`, `setup_closed`, `rate_limited` (429 mit `Retry-After`).
- Öffentliche Operationen stehen im Vertragstest (`publicOperations`); schreibende öffentliche Operationen zusätzlich mit Begründung in `api/vacuum-ignore.yaml`.
