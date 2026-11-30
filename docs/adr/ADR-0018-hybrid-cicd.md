# ADR-0018: Hybride CI/CD

- Status: Accepted

## Entscheidung
GitHub Actions für reguläre Tests/Checks/Builds; eigene isolierte Runner für sensible Release Builds und Signierung. Kein untrusted PR Code auf privilegierten Signierungsrunnern. Schlüssel nicht in Standard Secrets ablegen.

## Konsequenzen
- Runner möglichst kurzlebig/sauber.
- Signierung manuell/geschützt freigeben.
- kostenlose Nutzung und GitHub Konditionen regelmäßig prüfen.
