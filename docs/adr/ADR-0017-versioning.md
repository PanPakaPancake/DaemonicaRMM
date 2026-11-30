# ADR-0017: Koordinierte Releases und unabhängige Komponenten-Versionen

- Status: Accepted

## Entscheidung
Koordiniertes Produktrelease mit eigenen SemVer-Versionen je Komponente und zentralem signiertem Kompatibilitätsmanifest. Agent-Kompatibilität: aktuelle Hauptversion plus mindestens zwei vorherige Minor-Versionen, sofern Protokollkompatibilität vorliegt. Security Minimum kann angehoben werden.

## Konsequenzen
- Compatibility Tests über unterstützte Kombinationsmatrix.
- Protokoll, SDK und DB Schema separat versionieren.
- Migrationen und Rollback separat planen.
