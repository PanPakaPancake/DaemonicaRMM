# ADR-0006: PostgreSQL Shared Schema mit RLS

- Status: Accepted; sicherer Tenant Context muss vor Implementierung prototypisiert werden.

## Entscheidung
Eine PostgreSQL-Datenbank mit gemeinsamem Schema; jede mandantengebundene Tabelle hat `tenant_id`. RLS ist verpflichtende zweite Schutzschicht. App-Autorisierung bleibt zusätzlich verpflichtend.

## Konsequenzen
- DB Runtime Role kein Superuser, kein BYPASSRLS.
- `USING`/`WITH CHECK` und FORCE RLS wo sinnvoll.
- Composite FKs für tenant-scoped Beziehungen.
- Tenant Context aus serverseitig verifizierter Identität ableiten, nie aus Client Input.
- Transaktions-/Poolkontext sicher zurücksetzen.
- Manipulationsresistenter Tenant Context als POC/ADR: keine alleinige Sicherheit über frei setzbare Sessionvariable.
