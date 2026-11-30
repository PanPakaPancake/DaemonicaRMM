# Claude Code – verbindliche Projektanweisungen

Du arbeitest am Open-Source-Projekt **DaemonicaRMM**. Diese Datei ist die zentrale Arbeitsanweisung. Die fachlichen Details stehen in den verlinkten Dokumenten. Lies die für eine Aufgabe relevanten Spezifikationen vollständig, bevor du Architektur oder Code änderst.

## 1. Nicht verhandelbare Produktprinzipien

- Self-hosted first; kein verpflichtender Hersteller-Cloud-Dienst.
- Keine kostenpflichtigen Runtime-, Build-, Framework-, SaaS- oder API-Abhängigkeiten.
- Keine Telemetrie, Analytics, Call-home-Verbindungen oder extern nachgeladenen Frontend-Ressourcen ohne explizite Aktivierung.
- Externe Integrationen sind standardmäßig deaktiviert.
- AGPL-3.0-only ist das festgelegte Projektlizenzziel. Jede direkte und transitive Abhängigkeit muss vor Aufnahme lizenzrechtlich geprüft werden.
- „Alles kann, nichts muss“: sichere Defaults, optionale Module, geführte Bedienung. Sicherheitskontrollen sind nicht optional.
- Produktdaten und Kundeninhalte bleiben standardmäßig lokal auf der eigenen Installation.

Siehe `docs/release/ZERO_COST_POLICY.md` und `docs/product/PRODUCT_REQUIREMENTS.md`.

## 2. Architekturentscheidungen respektieren

- Backend: Go, `net/http`, Chi v5; modularer Monolith.
- Frontend: React + TypeScript + Vite; SPA.
- UI: shadcn/ui mit Base UI und Tailwind CSS v4; eigenes Designsystem.
- Routing: TanStack Router.
- Server State: TanStack Query. Lokaler UI-State: Zustand.
- Formulare: React Hook Form + Zod.
- Datenbank: PostgreSQL; Shared Database / Shared Schema mit `tenant_id` und RLS.
- Go-Datenbankzugriff: sqlc + pgx.
- Migrationen: Goose; SQL-first; keine automatischen Schemaänderungen beim normalen App-Start.
- Agenten: Rust.
- Windows-Agent: privilegierter Rust-Service plus separate Tauri-2-GUI; GUI im Benutzerkontext.
- Agent-Protokoll: Protocol Buffers; gRPC über HTTP/2 primär, separater WebSocket-Transportadapter als Fallback. Ein gemeinsames Nachrichtenmodell, keine Vermischung von gRPC und WebSocket-Protokollsemantik.
- Browser-Liveupdates: REST für reguläre APIs, SSE für Server-zu-Browser-Events und WebSockets für bidirektionale/interaktive Funktionen.
- Persistenz: PostgreSQL auch für interne Jobs, Outbox und Agent Command Queue; diese Domänen bleiben logisch getrennt.
- Monitoring-Zeitreihen: native PostgreSQL-Partitionierung; keine verpflichtende Zeitreihendatenbank.
- Deployment: Docker Compose auf einer Ubuntu-VM; lokal persistente Daten; zunächst keine HA-, Kubernetes-, Redis-, MinIO- oder Broker-Pflicht.

Siehe `docs/architecture/` und die ADRs. Ändere beschlossene Entscheidungen nicht stillschweigend.

## 3. Mandantentrennung – höchste Schutzpriorität

- Niemals eine vom Browser, Agent oder Webhook gelieferte `tenant_id` als Vertrauensquelle verwenden.
- Tenant-Kontext ausschließlich aus authentifizierter Identität und serverseitig geprüften Berechtigungen ableiten.
- Anwendungsautorisierung und PostgreSQL-RLS sind zwei unabhängige Schutzschichten.
- Die Runtime-DB-Rolle ist kein Superuser und besitzt kein `BYPASSRLS`.
- RLS-Policies müssen Lesen und Schreiben absichern (`USING` und `WITH CHECK`, wo passend).
- `FORCE ROW LEVEL SECURITY` verwenden, soweit technisch sinnvoll.
- Tenant-Kontext transaktionsgebunden setzen und beim Connection-Pooling sicher zurücksetzen.
- Composite Foreign Keys mit `tenant_id` verwenden, um mandantenübergreifende Referenzen auszuschließen.
- Der konkrete manipulationsresistente Datenbankkontext benötigt vor produktiver Implementierung ein ADR und einen Negativtest-Prototyp. Verlasse dich nicht allein auf eine frei setzbare Sessionvariable.
- Jede neue mandantengebundene Tabelle muss RLS, Grants, Indizes und Cross-Tenant-Tests in derselben Migration enthalten.

## 4. Security und Qualität sind Teil jeder Aufgabe

Ein Feature ist nicht fertig, nur weil der Code kompiliert.

Für jede Aufgabe:
1. Anforderungen und betroffene Vertrauensgrenzen lesen.
2. Vor dem Coding Missbrauchs- und Sicherheitsfälle identifizieren.
3. Tests vor oder parallel zur Implementierung schreiben.
4. Unit-, Integrations-, Contract- und Negativtests ergänzen, passend zur Änderung.
5. Linter, Formatter, SAST/Dependency-/Secret-/Lizenzprüfungen ausführen, sofern verfügbar.
6. Ergebnisse dokumentieren; nicht ausgeführte Prüfungen ausdrücklich als `NOT RUN` markieren.
7. Threat Model, Risikoregister, ADRs und Testnachweise bei relevanten Änderungen aktualisieren.

Niemals Tests, Security Gates, Linter, Regeln oder Typprüfungen entfernen oder abschwächen, nur um einen grünen Build zu erzeugen. Keine Sicherheitsbefunde verschweigen. Keine Restrisiken selbst als akzeptiert markieren. Für Freigaben oder Risikoakzeptanz ist menschliche Entscheidung erforderlich.

Siehe `docs/security/SECURITY_GATES.md` und `docs/security/SECURITY_BASELINE.md`.

## 5. Arbeitsregeln für Implementierungen

- Arbeite inkrementell in klar abgegrenzten PRs und Modulen.
- Vor einer größeren Implementierung: betroffene Schnittstellen, Datenmodelle, Fehlerfälle, Permissions und Tests skizzieren.
- API-first: REST-Verträge in OpenAPI definieren, bevor Backend und Frontend implementiert werden.
- Keine manuell duplizierten API-Typen, wenn sie aus dem Vertrag generierbar sind.
- Domain Events, Outbox und Background Jobs idempotent entwerfen.
- Kein Modul darf interne Tabellen eines anderen Moduls direkt manipulieren. Nutze definierte Interfaces oder Events.
- Keine zyklischen Modulabhängigkeiten.
- Keine unkontrollierten Shell-/SQL-Ausführungen aus Workflow-, Plugin- oder MCP-Schnittstellen.
- Keine Geheimnisse im Klartext in Datenbank, Logs, Tests, Screenshots oder Beispieldateien.
- Keine echten Kunden-, Benutzer- oder Zugangsdaten in Fixtures.
- Jede Änderung an externen Netzwerkverbindungen muss in `docs/integrations/INTEGRATION_FRAMEWORK.md` und im Egress-Inventar dokumentiert werden.

## 6. Frontend und Branding

Vor jeder UI-Arbeit `docs/design/DESIGN_GUIDE.md` lesen.

- Designrichtung: Elegant & Modern + Minimalistisch / Technisch.
- Dark Theme als Standard, mittlere und gezielte Neon-Akzente.
- Maskottchen dezent; keine Gaming-Oberfläche.
- Logo/Maskottchen nicht verzerren, umgestalten oder neue Varianten ohne Freigabe erstellen.
- Keine externen Fonts, CDNs, Tracking- oder Analytics-Ressourcen.
- Kontrast, Tastaturbedienung, Reduced Motion und WCAG-2.2-AA-Ziel prüfen.
- Keine Beispielzahlen aus Mockups als echte Produktdaten verwenden.

## 7. Agent- und Remote-Control-Sicherheit

- Privilegierter Windows-Service und Benutzer-GUI sind getrennte Prozesse und Vertrauensbereiche.
- GUI läuft nicht als SYSTEM und erhält keine implizite Privilegienausweitung.
- Linux-Agent ist Headless (systemd) mit separatem Diagnose-CLI.
- macOS ist zurückgestellt; keine 1.0-Abhängigkeit.
- Remote Control muss browserbasiert sein; keine separate Techniker-App voraussetzen.
- Eigene Remote-Control-Engine ist als WebRTC-basierte Richtung beschlossen; selbst gehostete Relay-Infrastruktur ist Ziel.
- Relay-only ist Standard; direkte P2P-Verbindungen nur optional nach expliziter MSP-Aktivierung und Sicherheitsprüfung.
- UAC, Windows Secure Desktop, macOS TCC und Linux-Desktopberechtigungen nicht umgehen.
- Agent-Aufträge besitzen eindeutige IDs, Priorität, Ablauf und nachvollziehbaren Status.
- Offline-Verhalten ist pro Auftragsart konfigurierbar.
- Routine-Session-Refresh darf laufende, ordnungsgemäß autorisierte Jobs nicht ständig unterbrechen. Widerruf, Sicherheitsquarantäne und expliziter Job-Abbruch müssen dennoch wirksam sein.

## 8. Workflow, Policy, Plugins und MCP

- Policy Engine und Workflow Engine bleiben getrennt.
- Policies entscheiden über Bedingungen und zulässige Aktionen; Workflows steuern Reihenfolge, Verzweigungen und Wartezeiten.
- Workflows verwenden ausschließlich registrierte, freigegebene Actions; kein generisches `execute_sql`, `run_shell` oder `execute_powershell`.
- MCP ist optional, standardmäßig deaktiviert; keine Umgehung von RBAC, Tenant-Isolation oder Freigaben.
- Plugins benötigen Herausgebersignatur und lokale Freigabe.
- WASM ist Standard; native Plugins laufen ausschließlich isoliert in separaten Prozessen.
- Ausführungsziele sind strikt getrennt: Endpoint, Server, Network Collector.

## 9. Kosten- und Lizenzprüfung

Vor Aufnahme jeder Dependency:
- Ist sie kostenlos ohne Nutzungsgrenze, die den Produktbetrieb später kostenpflichtig machen könnte?
- Ist der Quellcode verfügbar und die Lizenz mit AGPL-3.0-only kompatibel?
- Sind transitive Dependencies, Assets, Fonts, CLI-Tools und Build-Komponenten geprüft?
- Sind Telemetrie und externe Verbindungen deaktivierbar?
- Gibt es eine geeignete kostenfreie Alternative?

Wenn eine Funktion nur mit kostenpflichtigem Dienst nutzbar wäre, darf sie nicht als Kernfunktion vorausgesetzt werden. Sie kann optionaler Provider sein, sofern das Produkt ohne ihn vollständig nutzbar bleibt.

## 10. Dokumentation und Abschluss jeder Aufgabe

Am Ende jeder abgeschlossenen Arbeit liefere:
- geänderte Module und Dateien,
- API-/Schema-/Konfigurationsänderungen,
- ausgeführte Tests und exakte Ergebnisse,
- Security- und Lizenzprüfungen,
- offene Findings und Risiken,
- aktualisierte Dokumentation / ADRs,
- klare Aussage, was nicht geprüft oder nicht umgesetzt wurde.

Keine Behauptung von „sicher“, „vollständig“, „produktionsreif“ oder „10.000 Geräte unterstützt“ ohne entsprechende Belege.
