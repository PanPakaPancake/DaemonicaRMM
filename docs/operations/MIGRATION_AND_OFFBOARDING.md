# Migration und Kunden-Offboarding

## 1. CSV-Migration Wizard – 1.0

Importiert:
- Kunden und Standorte
- Geräte und Assets
- Benutzer und Gerätezuordnungen
- Tags und Custom Fields
- Netzwerkdaten und IP-Zuordnungen

Später: Monitoring-Konfigurationen, Skripte, Automatisierungen, Softwarepakete und direkte RMM-Connectoren (z. B. NinjaOne/Atera), nach separater Spezifikation.

## 2. Importablauf

1. Quelle/Vorlage auswählen.
2. Spalten zuordnen.
3. Format und Pflichtfelder validieren.
4. Dubletten/Konflikte erkennen.
5. Dry-Run mit Vorschau.
6. Konflikte einzeln oder gruppenweise behandeln.
7. Import ausdrücklich bestätigen.
8. Ergebnisbericht mit erstellt/aktualisiert/übersprungen/fehlgeschlagen.

## 3. Konfliktregeln

- Standard: keine automatische Überschreibung.
- Aktionen: überspringen, neu anlegen, ausgewählte Felder aktualisieren, manuell zuordnen.
- bestehende Datensätze nicht stillschweigend verändern.
- Importvorgang muss ausreichend protokolliert sein.
- Rückgängig-/Kompensationsfunktion ist als gewünschte Funktion zu spezifizieren; sie darf keine falsche Garantie geben, wenn externe Änderungen oder Folgeaktionen stattgefunden haben.

## 4. Sicherheit

- Imports tenant-bound.
- keine Rollen-/Adminrechte aus importierten Daten ohne Prüfung übernehmen.
- CSV/Formeln, Dateityp, Größe, Zeichensatz und Inhalte validieren.
- keine SQL-/Script-Ausführung aus importierten Feldern.
- sensible Daten minimieren und Audit.

## 5. Offboarding

Siehe `DATA_LIFECYCLE.md`. Export, Abhängigkeiten, Widerruf, Holds, Löschvorschau und ausdrückliche Freigabe sind Pflichtschritte.
