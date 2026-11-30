# Policy Engine und Workflow Engine

## 1. Trennung

**Policy Engine:** entscheidet, ob ein Check/Alert/Action unter den aktuellen Eigenschaften und Berechtigungen erlaubt bzw. fällig ist.  
**Workflow Engine:** führt einen veröffentlichten Ablauf mit Triggern, Bedingungen, Verzweigungen, Wartezeiten, Freigaben und Aktionen aus.

Die Policy Engine ist keine frei programmierbare universelle Skriptumgebung. Die Workflow Engine ist kein Ersatz für die Policy Engine.

## 2. Policy-Anwendungsfälle

- Sensor-/Checkprofile nach MSP, Kunde, Gerätegruppe und Gerät
- SLA-/Tag-basierte Benachrichtigungsregeln
- Ereignis-/Severity-basierte Routingentscheidungen
- Aktivierung bestimmter zusätzlicher Checks
- definierte Response- und Approval-Regeln
- Vorlagen- und Reportauswahl
- Wartungsfenster und Deploymentregeln

**Sicherheitsregel:** Mandatory security detections, Audit und notwendige interne Erfassung dürfen nicht durch SLA-basierte Notification-Filter abgeschaltet werden. SLA/Tags entscheiden über zusätzliche Checks, Kundenausgabe und Alarmkanäle; sie dürfen keine sicherheitskritische Erkennung ausblenden.

## 3. Hierarchische Vererbung

MSP → Kunde → Gerätegruppe → Gerät. Konkrete Konfliktauflösung und Mehrfachgruppenpriorität müssen explizit festgelegt werden. Keine implizite oder zufällige „last write wins“-Logik.

## 4. Workflow Designer – 1.0

- visueller Node-Editor mit Drag-and-drop
- Trigger Nodes: Monitoring, Incident, Webhook, Zeitplan, manuell, Geräte-/Kundenereignis
- Condition Nodes: SLA, Tags, Severity, Gerät, Capability, Wartungsfenster etc.
- AND/OR/NOT-Verknüpfungen und Branches
- Action Nodes: E-Mail, Webhook, PSA-Ticket, Incident-Zuweisung, freigegebene Agent-Aktion, Bericht, Policy-Änderung
- Control Nodes: Wait, Retry, Approval, Parallelität, Abbruch/Fehlerpfad
- Draft/Published Versioning
- Testmodus, Execution History und Node-Status
- persistente Ausführung

Sub-Workflows und Marketplace sind spätere Erweiterungen.

## 5. Sicherheitsgrenzen

- jeder Workflow gehört zu einem Tenant/Scope.
- jeder Node prüft die erforderlichen Scopes/RBAC.
- externe Eingaben werden validiert.
- keine beliebigen SQL-, Shell- oder PowerShell-Befehle direkt aus Nodes.
- nur registrierte Actions und freigegebene Sensor-/Automation-Funktionen.
- kritische Actions benötigen Approval gemäß Policy.
- Ausführungen sind idempotent oder besitzen kontrollierte Duplikatsemantik.
- veröffentlichte Version bleibt unveränderlich; Änderungen erzeugen neue Version.
- Simulieren/Testen darf produktive Actions nicht versehentlich ausführen.

## 6. Job- und Autorisierungslebenszyklus

Offline-Verhalten ist pro Auftragstyp konfigurierbar. Wartende Aufträge besitzen ID, Priorität, Ablaufzeit und Status. Vor dem Ausführungsbeginn wird Berechtigung erneut geprüft; eine Job-scoped Execution Authorization gilt für den konkreten Auftrag.

Regulärer Session-Refresh oder erneute Benutzeranmeldung darf einen bereits ordnungsgemäß autorisierten Auftrag nicht ständig unterbrechen. Längere Jobs werden an sicheren Ausführungspunkten geprüft/erneuert. Expliziter Job-Widerruf, Geräte-/Tenant-Sperre und Security Containment müssen wirksam bleiben. Nicht sicher abbrechbare Installer/Transaktionen werden kontrolliert beendet oder bis zum sicheren Punkt weitergeführt.
