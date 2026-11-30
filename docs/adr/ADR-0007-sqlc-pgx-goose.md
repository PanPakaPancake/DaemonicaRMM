# ADR-0007: sqlc + pgx und Goose

- Status: Accepted

## Entscheidung
SQL-first mit sqlc-generiertem Go-Code und pgx als PostgreSQL-Treiber. Goose für versionierte SQL-first-Migrationen. Migrationen laufen als separater Compose-Job mit privilegierten Zugangsdaten; normaler Backend-Start verändert kein Schema.

## Konsequenzen
- veröffentlichte Migrationen nicht editieren.
- Migrationen testen und auf RLS/Grants/Indexes prüfen.
- destruktive Änderungen benötigen ausdrückliche Freigabe und Recoveryplan.
