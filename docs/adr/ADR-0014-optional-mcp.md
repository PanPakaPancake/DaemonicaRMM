# ADR-0014: Optionaler MCP Server

- Status: Accepted

## Entscheidung
MCP Server ist in 1.0 optional und standardmäßig deaktiviert. Individuelle Freigabe pro KI-Client, Benutzer, Tenant und Berechtigungsbereich. Initial Read-only-Abfragen und eng begrenzte Aktionen wie Ticket erstellen oder freigegebenen Workflow starten.

## Konsequenzen
- aktuelle MCP Authorization Specification bei Implementierung beachten.
- Streamable HTTP als Remote-Transport-Ziel.
- keine generischen Shell-/SQL-/PowerShell-Tools.
- alle Tools verwenden interne Application Interfaces, RBAC, Tenant Check und Audit.
