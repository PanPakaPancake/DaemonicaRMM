# ADR-0021: CSV Migration und Kunden-Offboarding

- Status: Accepted

## Entscheidung
1.0: geführter CSV Wizard für Kunden, Standorte, Geräte/Assets, Benutzerzuordnungen, Tags, Custom Fields, Netzwerk/IP-Daten. Konflikte mit Vorschau und einzeln/gruppenweise bestätigten Aktionen; keine automatische Überschreibung. Offboarding Wizard mit Export, Abhängigkeitsprüfung, Widerruf, Retention/Hold, Vorschau, Freigabe und Audit.

## Konsequenzen
- Dry-Run vor tatsächlichem Import.
- Rückgängig-/Kompensationsfunktion noch technisch spezifizieren; keine Garantie ohne Bedingungen.
