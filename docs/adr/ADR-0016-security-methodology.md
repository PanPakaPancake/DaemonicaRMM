# ADR-0016: Sicherheitsmethodik und Security Gates

- Status: Accepted

## Entscheidung
STRIDE + Attack Trees; OWASP ASVS 5.0.0 Level 2 als Basis und ausgewählte Level-3-Anforderungen für kritische Bereiche. Feste Security Gates 0–6 während des Lebenszyklus. Externer Pentest ist keine Pflicht vor 1.0.

## Konsequenzen
- Prüfberichte mit Commit, Tools, Ergebnissen, Findings und Evidence.
- `NOT RUN` ist nicht bestanden.
- Tests/Prüfungen dürfen nicht zum Grünfärben abgeschwächt werden.
- Risk Acceptance nur menschlich.
