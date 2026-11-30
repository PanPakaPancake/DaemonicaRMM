# ADR-0004: Go modularer Monolith

- Status: Accepted

## Entscheidung
Go mit `net/http` und Chi v5. Ein modularer Monolith mit klar getrennten Domänen und internen Interfaces. Module kommunizieren synchron über Go-Interfaces und asynchron über Domain Events.

## Konsequenzen
- keine zyklischen Abhängigkeiten.
- keine direkten Cross-Module-Schreibzugriffe auf fremde Tabellen.
- Transactional Outbox für zuverlässige Domain Events.
- Microservices erst bei begründetem Bedarf, nicht als 1.0-Standard.
