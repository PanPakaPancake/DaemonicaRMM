# ADR-0001: Zero-Cost & Self-Hosted First

- Status: Accepted
- Entscheidung: Keine verpflichtenden kostenpflichtigen Runtime-/Build-Abhängigkeiten, SaaS- oder Hersteller-Cloud-Dienste.

## Kontext
DaemonicaRMM wird als kostenlos nutzbares Open-Source-Projekt ohne geplante Einnahmen entwickelt. Verfügbar sind GitHub, eigene Domain/DNS und eine Hostinger VPS.

## Entscheidung
Self-hosted Betrieb, freie kompatible Open-Source-Abhängigkeiten, lokale Persistenz, optionale externe Connectoren. Kostenpflichtige Kundenkonten (z. B. M365/PSA) dürfen optionale Provider sein, wenn der Kunde eigene Lizenzen besitzt und eine kostenfreie Baseline verfügbar bleibt.

## Konsequenzen
- Jede direkte/transitive Dependency vor Aufnahme prüfen.
- Free-Tier-Limits sind keine Grundlage, wenn sie Wachstum zur Zahlung zwingen.
- Signierung und macOS-Notarisierung werden nur über einen kostenlosen Weg oder separate Finanzierung umgesetzt.
- Spenden sind freiwillig und dürfen keine Kernfunktion freischalten.
