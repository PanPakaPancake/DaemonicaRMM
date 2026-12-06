# Daten- und Speicherarchitektur

## 1. PostgreSQL als einzige verpflichtende Datenbank

- Shared Database / Shared Schema.
- Jede mandantengebundene Tabelle enthält `tenant_id`.
- PostgreSQL Row-Level Security für mandantengebundene Tabellen.
- `USING` und `WITH CHECK` Policies entsprechend der Operation.
- `FORCE ROW LEVEL SECURITY`, soweit sinnvoll.
- Runtime-DB-Rolle ist weder Superuser noch `BYPASSRLS`.
- Migrationen werden durch getrennte privilegierte Rolle ausgeführt.
- `sqlc + pgx` für explizite, typsichere Abfragen.
- Composite Primary/Unique/Foreign Keys enthalten `tenant_id`, wo fachlich erforderlich.

## 2. Tenant Context – Sicherheitsanforderung und offene technische Entscheidung

Die Tenant-ID aus HTTP-Requests, Agent-Nachrichten, Webhooks oder MCP-Parametern ist niemals vertrauenswürdig. Der Backend-Dienst leitet den Tenant aus verifizierter Identität und Berechtigungen ab.

Der DB-Kontext muss pro Transaktion gesetzt und beim Connection-Pooling sicher zurückgesetzt werden. Eine frei setzbare PostgreSQL-Sessionvariable darf nicht als alleiniger Sicherheitsanker gelten.

**Stand 2026-12-06:** Umgesetzt nach ADR-0022, siehe `docs/architecture/TENANT_CONTEXT.md`.

**Ursprüngliche Anforderung:** ADR/PoC für einen manipulationsresistenten Tenant Context. Dabei sind SQL-Injection, Pool-Reuse, SECURITY DEFINER, Rollenrechte, Signatur-/HMAC-Verifikation und Wartbarkeit zu untersuchen. Nicht vorab eine konkrete kryptografische Lösung als beschlossen implementieren.

## 3. Zeitreihen und Monitoring

- native PostgreSQL-Zeitpartitionierung.
- Messwerte in Batches schreiben.
- kritische Events separat und priorisiert erfassen.
- Rohwerte und aggregierte Daten trennen.
- Retention konfigurierbar.
- getrennte Indizes für Tenant, Device, Sensor und Zeitbereich.
- RLS auch bei Partitionen und Partitionserstellung prüfen.
- keine TimescaleDB-Pflicht.

## 4. Job-Persistenz

PostgreSQL wird für drei getrennte Jobdomänen genutzt:

1. Transactional Outbox.
2. interne Background Jobs.
3. Agent Command Queue.

Jede Domäne hat eigene Tabellen, Statusmodelle, Retention, Berechtigungs- und Lebenszyklusregeln. Worker können `FOR UPDATE SKIP LOCKED` und Leases verwenden. Verarbeitung ist idempotent; Retry mit Exponential Backoff/Jitter; Dead-Letter-/Fehlerzustände dokumentieren.

## 5. Lokale Dateispeicherung

- lokales Dateisystem ist Standard.
- Persistenz über Docker Volumes / explizite Host-Verzeichnisse.
- keine Pflicht für S3/MinIO.
- Storage-Interface kann spätere optionale Provider ermöglichen.
- Paket-Uploads müssen signiert/gehasht, typgeprüft, größenbegrenzt und mandantengebunden sein.

## 6. Backup-Kompatibilität

Keine eigene Backup Engine in 1.0. Die Installation soll VM-/Host-Backups (z. B. Veeam oder vergleichbar) ermöglichen. PostgreSQL muss konsistent gesichert werden. Die konkrete VSS-/Snapshot-/WAL-Strategie hängt vom Backup-Produkt und dem Containerbetrieb ab und muss in einem Restore-Test bewiesen werden. Ein erfolgreicher Backup-Job ohne Test-Restore ist kein ausreichender Nachweis.
