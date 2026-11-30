# Quality Strategy

## Ziel

Qualitätssicherung ist ein kontinuierlicher Teil der Entwicklung. Ein Feature ist erst fertig, wenn es implementiert, automatisiert geprüft, sicherheitsbewertet, dokumentiert und in den betroffenen Integrationspfaden verifiziert wurde.

## Testebenen

| Testebene | Zweck | Beispiele |
|---|---|---|
| Unit | reine Fachlogik isoliert prüfen | Policy-Auswertung, Parser, Zustandsautomaten |
| Component | Modulverhalten und Interfaces | Device Service, Incident Lifecycle, Template Renderer |
| Integration | echte Zusammenarbeit mit Infrastruktur | PostgreSQL/RLS, Goose, Outbox, Job Queue, SMTP Test Server |
| Contract | Schnittstellenkompatibilität | OpenAPI, Protobuf, gRPC, WebSocket-Fallback, SSE, Webhooks |
| End-to-End | Benutzerpfade im Portal und Agent | Enrollment, Monitoring, Patchjob, Remote Session |
| Security Negative | unzulässige Aktionen müssen scheitern | Cross-Tenant, IDOR, Scope Escalation, Replay, falscher Signierschlüssel |
| Load / Resilience | Kapazität und Ausfallverhalten | Agent-Reconnect, Telemetrie-Batches, Queue, TURN Relay |
| Visual / Accessibility | Gestaltung und Bedienbarkeit | Screenshot Regression, Keyboard, Focus, Contrast, Reduced Motion |

## Verbindliche Qualitätsregeln

- Jede neue Fachfunktion erhält Tests für Normal-, Rand- und Fehlerfälle.
- Sicherheitsrelevante Funktionen erhalten negative/abuse-case Tests.
- Kein Mock darf die zentrale Sicherheitskontrolle vollständig ersetzen; mindestens relevante Integrationstests nutzen echte PostgreSQL-Instanzen und RLS.
- Contract-Tests laufen für REST und Agent-Transporte.
- Datenbankmigrationen werden aus leerer DB und von unterstützten Vorgängerversionen getestet.
- Import-/Offboarding-Abläufe testen Preview, Freigabe, Teilfehler und Audit.
- Job-/Workflow-Verarbeitung auf Duplikate, Retry, Timeout, Abbruch und Wiederanlauf testen.
- UI-Tests prüfen Loading, Empty, Error, Permission Denied und responsive Darstellung.
- Lasttests müssen reale Verteilung von Sensoren/Intervallen/Batchgrößen/Onlinequote abbilden.
- Ergebnisse werden mit Commit/Build-ID dokumentiert.

## Mindestprüfungen je Änderung

1. Formatter und Linter aller betroffenen Sprachen.
2. Unit- und betroffene Component Tests.
3. Integration/Contract Tests je geänderte Schnittstelle.
4. Security Tests für betroffene Trust Boundaries.
5. Dependency-, Lizenz- und Secret Scan.
6. aktualisierte Dokumentation / ADR / Threat Model.

Nicht ausgeführte Prüfungen werden `NOT RUN` markiert. Fehlgeschlagene Prüfungen dürfen nicht entfernt, ignoriert oder abgeschwächt werden, um eine erfolgreiche Pipeline vorzutäuschen.

## Testumgebungen

Bevorzugt kostenlose, lokal ausführbare Testumgebungen und Container. Keine Pflicht für bezahlte SaaS-Testdienste. Testdaten müssen synthetisch und mandantenspezifisch sein. Secrets und echte Kundendaten gehören nicht in Fixtures.

## Performance-Nachweise

10.000 registrierte Geräte allein sind kein ausreichendes Lastprofil. Tests müssen mindestens variieren:
- registrierte und gleichzeitig online Agents
- Sensoranzahl und Intervallprofile
- Batchgröße und kritische Eventrate
- Jobqueue und Wiederverbindungs-Sturm
- Anzahl gleichzeitiger Remote-Sessions und Bitrate
- PostgreSQL Partitionen, Retention Jobs und Reports

Kapazitätsaussagen nennen Hardware, Testdauer, Verteilung, Messwerte und Grenzen.
