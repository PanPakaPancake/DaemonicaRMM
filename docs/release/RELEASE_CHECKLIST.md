# Release Checklist

## Vor Release

- [ ] Release-Umfang und Kompatibilitätsmanifest geprüft
- [ ] Alle Release Gates abgeschlossen
- [ ] Keine Critical-/High-Security-Findings offen
- [ ] Abweichungen/Restrisiken durch zuständige menschliche Person bewertet
- [ ] Unit-, Integration-, E2E-, Contract- und Negativtests bestanden
- [ ] Lizenzprüfung + SBOM aktuell
- [ ] Dependency-/Container-/Secret-/SAST-Prüfungen bestanden
- [ ] Datenbankmigration und Upgradepfad getestet
- [ ] Frische Docker-Compose-Installation getestet
- [ ] Restore aus VM-/Host-Backup getestet
- [ ] Lasttests und Kapazitätsgrenzen dokumentiert
- [ ] Dokumentation und Nutzerhinweise aktualisiert
- [ ] Release-Manifest / Checksums / Build-Provenance vorhanden
- [ ] Signierung gemäß aktueller Code-Signing-Policy überprüft
- [ ] Installer/Updater/Agent-Signaturen verifiziert, falls vorhanden
- [ ] Changelog und bekannte Einschränkungen veröffentlicht
- [ ] Release menschlich freigegeben

## Nach Release

- [ ] Downloads und Checksums geprüft
- [ ] Installations-/Upgrade Smoke Test
- [ ] Incident-/Vulnerability-Monitoring für Release aktiv
- [ ] Rückmeldungen/Issues triagiert
- [ ] Signierungs-/Build-Reports archiviert
