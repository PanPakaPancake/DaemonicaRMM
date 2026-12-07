# Tenant-Kontext und Mandantentrennung in der Datenbank

**Stand:** 2026-12-06 (Phase 1 / M2)
**Bezug:** ADR-0006, ADR-0022, CLAUDE.md Abschnitt 3, R-001
**Code:** `server/internal/db/` (Migrationen, `tenantctx`, `dbadmin`, `schemacheck`, Tests in `dbtests`)

Diese Seite beschreibt, wie die Mandantentrennung im Produktcode umgesetzt ist und welche Regeln jede neue Tabelle erfüllen muss.

## 1. Zwei unabhängige Schutzschichten

1. **Anwendung:** Das Backend leitet die erlaubten Mandanten aus der angemeldeten Identität ab (ab M5). Eine `tenant_id` aus Browser, Agent oder Webhook ist nie die Vertrauensquelle.
2. **Datenbank (RLS):** Jede Transaktion trägt einen **signierten, verbindungsgebundenen** Kontext (`daemonica.ctx`). Die Datenbank prüft ihn selbst in `ctx.allowed_tenants()` und zeigt nur Zeilen dieser Mandanten. Ein Fehler in der Anwendung oder eine SQL-Injection kann so keine fremden Mandanten freischalten.

## 2. Rollen

| Rolle | Login | Zweck |
| --- | --- | --- |
| `daemonica_app` | ja | Laufzeit. Nur DML auf freigegebene Tabellen, keine Mitgliedschaften, kein BYPASSRLS, kein CREATE, kein TEMP |
| `daemonica_worker` | ja | Laufzeit der Hintergrundverarbeitung (ab M4, `AUDIT_JOBS_OUTBOX.md`); gleiche Einschränkungen wie `daemonica_app`, Queue-Zugriffe nur über `sys`-Funktionen |
| `daemonica_migrator` | ja | Migrationen und Schlüsselverwaltung; darf die drei Besitzerrollen annehmen |
| `daemonica_owner` | nein | Besitzer der Fachtabellen; unterliegt durch `FORCE` selbst RLS |
| `daemonica_ctx` | nein | Besitzer von HMAC-Schlüsseln und Prüffunktion |
| `daemonica_system` | nein | Besitzer eng begrenzter Systemfunktionen ohne Mandantenbezug (Abschnitt 5) |

`daemonica-server db bootstrap` legt die Rollen an und setzt bei jedem Lauf ihre Attribute wieder auf die sicheren Werte (idempotent). Passwörter werden nur als SCRAM-Verifier übertragen.

## 3. Regeln für jede mandantengebundene Tabelle

In **derselben Migration** wie die Tabelle:

1. Spalte `tenant_id uuid NOT NULL` mit Fremdschlüssel auf `core.tenants (id)`.
2. `SELECT ctx.apply_tenant_rls('<schema>.<tabelle>');` aufrufen. Das setzt `ENABLE` und `FORCE ROW LEVEL SECURITY` und die Standard-Policy `tenant_isolation` mit `USING` und `WITH CHECK`.
3. Primärschlüssel und Fremdschlüssel zwischen Mandantentabellen **immer mit `tenant_id`** (Composite Keys). PostgreSQL prüft Fremdschlüssel ohne RLS; nur der Composite Key verhindert Verweise auf fremde Mandanten.
4. Grants für `daemonica_app` nur so weit nötig (z. B. kein `DELETE`, wenn fachlich nicht vorgesehen).
5. Indizes, die mit `tenant_id` beginnen.
6. Cross-Tenant-Negativtests (SELECT, INSERT, UPDATE, DELETE, JOIN, FK) im selben PR, nach dem Muster in `server/internal/db/dbtests/crosstenant_test.go`.

Die **automatische Schutzprüfung** (`schemacheck`, auch als `daemonica-server db check`) läuft in jedem Testlauf gegen das migrierte Schema und meldet:

| Regel | Bedeutung |
| --- | --- |
| `rls-enable`, `rls-force` | Tabelle mit `tenant_id` ohne RLS bzw. ohne FORCE |
| `policy-missing`, `policy-shape` | Standard-Policy fehlt oder weicht ab (z. B. `WITH CHECK (true)`) |
| `policy-role` | zusätzliche erweiternde Policy für eine andere Rolle als `daemonica_system` |
| `fk-composite` | Fremdschlüssel zwischen Mandantentabellen ohne `tenant_id` |
| `fk-global-to-tenant` | globale Tabelle verweist auf Mandantendaten |
| `app-privilege` | eine Laufzeitrolle (`daemonica_app`, `daemonica_worker`) hat direkte Rechte auf eine Partition oder auf `ctx` |
| `owner-bypass` | Objekt gehört einem Superuser oder einer Rolle mit BYPASSRLS |
| `role-attributes`, `role-membership` | Projektrolle zu mächtig; eine Laufzeitrolle ist Mitglied einer Rolle |
| `definer-owner`, `definer-search-path`, `definer-public` | unsichere `SECURITY DEFINER`-Funktion |

## 4. Partitionierte Tabellen (Auflage ADR-0022)

- Partitionen erben RLS **nicht**. `ctx.apply_tenant_rls` wird für die Elterntabelle **und jede Partition** aufgerufen.
- Die Laufzeitrolle bekommt Rechte nur auf die Elterntabelle, **nie** auf Partitionen. Abfragen über die Elterntabelle wenden deren Policy an; direkter Zugriff auf eine Partition wird mit „permission denied“ abgewiesen.
- Beides prüft `schemacheck`; die Tests decken Einfügen, Verschieben zwischen Partitionen und direkten Partitionszugriff ab.
- Partitionen, die später zur Laufzeit angelegt werden (Messwerte, Phase 3), entstehen über eine Systemfunktion nach Abschnitt 5, die `apply_tenant_rls` aufruft.

## 5. Systemjobs ohne Mandantenbezug (Auflage ADR-0022)

Manche Wartungsaufgaben betreffen alle Mandanten (abgelaufene Daten löschen, Leases zurückgeben, Partitionen anlegen). Dafür gibt es **kein BYPASSRLS**, sondern:

1. eine `SECURITY DEFINER`-Funktion im Schema `sys`, Besitzer `daemonica_system`, mit `SET search_path = pg_catalog, pg_temp`, ohne `EXECUTE` für PUBLIC;
2. eine zusätzliche Policy **nur für `daemonica_system`**, so eng wie möglich (z. B. `USING (expires_at < now())`);
3. Rechte für `daemonica_system` nur auf die betroffenen Tabellen und Spalten;
4. `EXECUTE` nur für die Rolle, die den Job ausführt (seit M4 `daemonica_worker`);
5. die Funktion gibt keine Zeileninhalte zurück, nur Zähler oder IDs, die der Aufrufer ohnehin im Mandantenkontext weiterverarbeitet.

Beispiel und Test: `TestSystemJobPattern` in `server/internal/db/dbtests/crosstenant_test.go`.

## 6. Schlüsselrotation (Auflage ADR-0022)

Der HMAC-Schlüssel liegt in `ctx.hmac_keys` (nur `daemonica_ctx` lesbar) und als Datei beim Server (Rechte 0600, nicht in Git oder Image). Mehrere Schlüssel dürfen gleichzeitig gelten.

1. `daemonica-server db ctx-key add -id k2 -out /pfad/ctx-k2.key` erzeugt einen neuen Schlüssel, schreibt die Datei und hinterlegt ihn in der Datenbank.
2. Server auf die neue Datei umstellen und neu starten (ab M5/M8 über die Konfiguration).
3. Frühestens nach Ablauf der Kontext-Gültigkeit (60 s) `daemonica-server db ctx-key retire -id k1`. Ab dann werden mit k1 signierte Kontexte abgelehnt.

Der letzte Schlüssel lässt sich nicht löschen. Getestet in `TestKeyRotation`.

## 7. Zeitkonstanter Signaturvergleich (Auflage ADR-0022)

`ctx.allowed_tenants()` prüft vor jeder Dekodierung das Format (Hex in Kleinbuchstaben, feste Signaturlänge, Obergrenze 256 KiB) und vergleicht alle 32 Byte der Signatur per XOR, unabhängig davon, wo die erste Abweichung liegt. Tests ändern gezielt das erste und das letzte Signaturbyte. Eine Zeitmessung ist nicht Teil der Tests; die Bewertung erfolgt im Security Review.

## 8. sqlc (Auflage ADR-0022)

`server/sqlc.yaml` erzeugt Abfragecode aus `internal/db/queries/*.sql` und dem Schema der Migrationen. Der Code nimmt eine `pgx.Tx` entgegen; Abfragen laufen deshalb in `tenantctx.Signer.InTx` mit gesetztem Kontext. Die CI prüft mit `sqlc diff`, dass der eingecheckte Code aktuell ist.

## 9. Grenzen

- Schützt gegen SQL-Injection und Fehler in der Anwendung, **nicht** gegen Codeausführung im Backend (wer den HMAC-Schlüssel lesen kann, kann Kontexte signieren) und nicht gegen einen kompromittierten Datenbank-Superuser.
- Kein Transaktions-Pooler (PgBouncer im Transaktionsmodus), solange die PID-Bindung gilt.
- Ein sessionweit (statt transaktionslokal) gesetzter Kontext gilt höchstens bis zu seinem Ablauf auf derselben Verbindung (getestet).
