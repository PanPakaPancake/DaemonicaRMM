# ADR-0003: Docker Compose als Single-Host-Standard

- Status: Accepted

## Entscheidung
Initialbetrieb auf einer Ubuntu-VM über Docker Compose. Keine verpflichtende HA-Cluster-, Kubernetes- oder Multi-Host-Orchestrierung in 1.0. Datenbank, Cache und Paketstorage bleiben lokal; PostgreSQL ist die einzige Pflichtdatenbank.

## Konsequenzen
- modularer Dienstzuschnitt, aber modularer Monolith.
- lokale persistente Volumes.
- spätere Auslagerung einzelner Dienste möglich.
- 10.000-Agent-Ziel nur nach Lasttest; vorhandene VPS ist Entwicklungs-/Pilotumgebung.
- keine eigene Backup Engine; VM-/Host-Backup samt getesteter PostgreSQL-Wiederherstellung.
