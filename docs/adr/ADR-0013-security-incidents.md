# ADR-0013: Security Incident Management

- Status: Accepted

## Entscheidung
Eigenständiges Incident-Modul in 1.0. Severity: Critical, High, Medium, Low, Informational. Optionale Eskalationsregeln, manuelle oder optional automatische Zuweisung. Low/Informational können nach Verifikation/Stabilitätsfenster automatisch schließen; Critical/High manuell; Medium standardmäßig manuell. Evidence-Standardaufbewahrung 12 Monate ab Abschluss, konfigurierbar.

## Konsequenzen
- vollständiger Lifecycle Detection → Triage → Investigation → Containment → Remediation → Recovery → Closure.
- Evidence: Hash, Zeit, Herkunft, Integrität, Zugriffsaudit.
- externe Penetrationstestpflicht für 1.0 ist nicht beschlossen.
