# ADR-0011: Policy Engine, Workflow Engine und PostgreSQL Jobs

- Status: Accepted

## Entscheidung
Policy Engine und Workflow Engine sind getrennt. PostgreSQL dient initial als Queue für Outbox, interne Background Jobs und Agent Commands; drei getrennte fachliche Domänen. Visueller Workflow Designer in 1.0 mit Triggern, Conditions, Actions, AND/OR, Wait, Retry, Approval, Versionierung, Test und History.

## Konsequenzen
- `SKIP LOCKED`, Leases, Idempotency, Retry/Dead Letter.
- Offline-Verhalten pro Jobklasse.
- keine generischen Shell-/SQL-Actions aus Workflow.
- Revalidierung vor Auftragsstart und an sicheren Punkten; routinemäßige Sessionerneuerung darf laufende autorisierte Jobs nicht ständig abbrechen.
