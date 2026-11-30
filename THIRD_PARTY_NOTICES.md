# Third-Party Notices

Dieses Dokument wird mit jeder Veröffentlichung aus der geprüften Dependency-Liste und SBOM aktualisiert.

Für jede direkte und transitive Abhängigkeit sind mindestens zu erfassen:

- Name und Version
- Quellrepository / Herkunft
- SPDX-Lizenz-Identifier und Lizenztext bzw. Notice-Anforderungen
- direkte oder transitive Abhängigkeit
- Runtime-, Build-, Test- oder Asset-Abhängigkeit
- verwendete Komponenten und ggf. Modifikationen
- Prüfergebnis der Lizenzkompatibilität mit `AGPL-3.0-only`

**Regel:** „OSI-approved“ allein reicht nicht als Kompatibilitätsprüfung. Jede Lizenzkombination, jede Font-/Icon-/Bildlizenz und jede mitgelieferte Binärdatei muss geprüft werden. Ungeklärte Abhängigkeiten blockieren die Aufnahme in einen Release-Build.
