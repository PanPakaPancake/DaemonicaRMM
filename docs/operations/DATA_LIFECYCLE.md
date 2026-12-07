# Datenlebenszyklus, Retention und Offboarding

## 1. Klassifizierung

Mindestens unterscheiden:
- technische Messwerte
- technische Betriebslogs
- Audit- und Security Events
- Incident Evidence
- Stammdaten / Benutzer / Geräte
- Integrations-Secrets
- Paket-/Plugin-Artefakte
- Berichte / Exporte

Für jede Kategorie: Zweck, Quelle, Tenant Scope, Sensitivität, Speicherort, Retention, Export-/Löschpfad und Auditpflicht dokumentieren.

## 2. Aufbewahrung

Vorkonfigurierte Profile:
- Standardbetrieb
- Erhöhte Sicherheitsanforderungen
- Kurze Datenaufbewahrung
- Individuelles Unternehmensprofil

Startwerte:
- Security Audit Logs: 12 Monate
- detaillierte technische Logs: 90 Tage
- Incident Evidence: 12 Monate nach Abschluss
- Monitoring-Messwerte und Operational History: konfigurierbar
- Interne Jobs und Outbox-Events (technisch, ab M4): erledigt 7 Tage, fehlgeschlagen („dead“) 30 Tage; feste Werte, siehe `docs/architecture/AUDIT_JOBS_OUTBOX.md`
- Browser-Sitzungen und Einmal-Codes (ab M5): 7 Tage nach Ablauf oder Widerruf gelöscht (Wartungsaufgabe `iam.purge`). Gespeichert sind nur Token-Hashes, Zeiten und der gekürzte User-Agent (für die Sitzungsliste), keine IP-Adressen. Anmeldeereignisse bleiben im Audit-Log des MSP-Mandanten.
- MFA (ab M5 Teil 2a): TOTP-Geheimnis verschlüsselt, Wiederherstellungscodes nur als Hash. Beides wird gelöscht, sobald der Benutzer den Faktor entfernt oder neue Codes erzeugt; eine nicht bestätigte TOTP-Einrichtung verfällt nach 10 Minuten (die Zeile bleibt bis zur nächsten Einrichtung oder Entfernung, ist aber nicht mehr nutzbar).

Profile sind keine Rechtsberatung. Gesetzliche/vertragliche Pflichten und rechtliche Aufbewahrungssperren müssen vor Löschung berücksichtigt werden.

## 3. Lösch- und Exportprozesse

- Export-Preview und Dateninventar.
- klare Zusammenfassung, welche Tabellen, Dateien, Verbindungen und Agenten betroffen sind.
- rechtliche Holds und Evidence-Aufbewahrung berücksichtigen.
- ausdrückliche Freigabe vor destruktiver Löschung.
- Löschung/Ausnahme vollständig auditieren.
- keine Tenant-Daten durch anonymisierte Aggregationen rückidentifizierbar lassen.

## 4. Kunden-Offboarding Wizard

Schritte:
1. Kunde auswählen und abhängige Standorte/Assets/Benutzer/Integrationen ermitteln.
2. vollständigen Datenexport vorbereiten.
3. Integrationen, Agents, Zertifikate, API Tokens, Webhooks und Workflows auflisten.
4. Zugänge und Geräteidentitäten kontrolliert widerrufen.
5. Retention und rechtliche Holds prüfen.
6. Löschvorschau und Auswirkungen anzeigen.
7. ausdrückliche Freigabe und Durchführung.
8. Abschlussbericht und Audit.

## 5. Incident Evidence

- unveränderte Originale bzw. versionierte/append-only Nachweise
- Hashwert, Zeitpunkt, Herkunft und Erfassungsmetadaten
- Zugriffsauditierung
- verschlüsselte Speicherung
- 12 Monate nach Abschluss als Standard, konfigurierbar
- automatische Löschung erst nach Prüfung von Holds/Retention-Regeln
