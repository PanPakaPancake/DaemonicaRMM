# ADR-0015: Notification, Report Designer und Webhooks

- Status: Accepted

## Entscheidung
SMTP frei konfigurierbar; optional Microsoft 365 über Microsoft Graph. Visueller SharePoint-ähnlicher Designer mit Widgets, Variablen, Bedingungen und Renderern für HTML-Mail/PDF/Web/CSV. Vorlagen hierarchisch (MSP, Kunde, Regel, individuelle Anpassung) und dynamisch nach SLA/Tags/Kundenattributen. Webhooks ein- und ausgehend; eingehende Events starten nur freigegebene Workflows.

## Konsequenzen
- dynamische Regelkonflikte und Priorität müssen explizit modelliert und simuliert werden.
- keine freie SQL-/Skript-Ausführung in Templates.
- M365 ist optional und nutzt Kunden-Tenant.
