# Initial Risk Register

**Status:** Initiale Architektur-Risiken – noch keine bestätigten Schwachstellen. Bewertung und Eigentümer werden im Projektbetrieb ergänzt.

| ID | Risiko | Startbewertung | erforderliche Maßnahme / Gate |
|---|---|---|---|
| R-001 | Manipulierter Tenant Context / Cross-Tenant Data Access | Kritisch | RLS-POC, App AuthZ, Pool-Reuse-/SQLi-/FK-Negativtests |
| R-002 | Überprivilegierter Agent oder IPC-Missbrauch | Hoch | Prozess-/Token-/ACL-Trennung, minimale Rechte, IPC AuthZ Tests |
| R-003 | Missbrauch privilegierter Remote Actions | Kritisch | Session AuthZ, Consent/Policy, Job-scoped Auth, Audit, negative tests |
| R-004 | Remote Control Performance/Relay Bottleneck | Hoch | WebRTC POC, Last- und Netzwerkprofile (PoC E: 1080p/VP8 nur über eigenes TURN-Relay im Browser nachgewiesen, ca. 2 Mbit/s je Sitzung; Relay-CPU gering, bei 50 Sitzungen 0,3 Kerne und 0,01 % Verlust; Bandbreite ist der Kostentreiber; echtes WAN und echte Bildschirmaufnahme offen) |
| R-005 | Plugin Sandbox Escape / malicious plugin | Kritisch | WASM Runtime POC, native OS sandbox, signature + local trust (PoC G: wasmtime mit Fuel-, Zeit-, Speicher-, Stack- und Ausgabegrenzen, Default-deny-Importen und Ed25519-Signatur über Manifest und Code in einem eingeschränkten Kindprozess unter Linux nachgewiesen; Windows-Prozess-Sandbox (AppContainer/Job Object) noch offen; Runtime-Sicherheitsupdates sind Teil des Agent-Updates) (E-10, Timo 2026-11-30: native Plugins schon in 1.0 → vorher eigener PoC für Prozess-Sandbox Windows/Linux und ADR) |
| R-006 | OAuth/API Token misuse | Hoch | opaque tokens, scopes, revocation, short lifetime, audit |
| R-007 | PKI Root/Intermediate compromise | Kritisch | key ceremony, offline root, separation, rotation/revocation |
| R-008 | Agent update supply chain tampering | Kritisch | signed manifest, artifact verification, rollback control, provenance |
| R-009 | SignPath Foundation eligibility not granted | Hoch | early written eligibility review; fallback to unsigned/checksum or defer release (E-05, Timo 2026-11-30: SignPath-Antrag kurz vor dem ersten Release) |
| R-010 | macOS signing/notarization incurs cost | Mittel | macOS postponed until zero-cost path or funding |
| R-011 | 10,000-agent performance not achieved on small VPS | Hoch | load tests; no capacity claims without evidence (PoC F: 10.000 simulierte Agents auf 4 Kernen gemessen, Gateway/Queue ohne Engpass; kein Kapazitätsnachweis, da Einzelhost ohne echtes Netz) (E-04, Timo 2026-11-30: Referenz-VM 4 Kerne / 16 GB / 500 GB SSD; Leistungsaussagen nur für diese Größe nach Messung) |
| R-012 | PostgreSQL queue/telemetry contention | Hoch | workload isolation, partitions, batch size, queue indexes, load tests (PoC F: Speicherbedarf der Rohmesswerte ≈ 38 GB/Tag im Referenzprofil ist erster Engpass; COPY unter RLS nicht möglich, INSERT mit unnest ausreichend) (E-02, Timo 2026-11-30: Rohwerte 48 h, 5-Minuten-Aggregate 30 Tage, Stundenaggregate 13 Monate, kompaktes Format, Partitionen löschen) |
| R-013 | Policy rules suppress essential security detection | Hoch | baseline detection separate from alerting and SLA routing; tests |
| R-014 | Job authorization refresh interrupts long-running jobs | Hoch | job-scoped authorization and safe checkpoints; revocation tests |
| R-015 | Outgoing webhook SSRF / DNS rebinding | Hoch | destination policy, DNS validation, egress controls, tests |
| R-016 | M365 app permissions too broad | Hoch | least privilege, dedicated mailbox, tenant/customer consent, explicit docs |
| R-017 | Data retention/offboarding deletes required evidence | Hoch | legal hold, export preview, deletion preview and audit |
| R-018 | Free tier/dependency becomes paid or restricted | Hoch | dependency audit and zero-cost check on each update |
| R-019 | Browser/OS desktop permissions block remote input | Hoch | early platform POC and transparent capability state |
| R-020 | Agent fallback protocol diverges from gRPC semantics | Mittel | shared protobuf messages and cross-transport contract tests (PoC B: Contract-Suite über beide Transporte vorhanden) |
| R-021 | TLS-terminierender Reverse Proxy verliert die mTLS-Geräteidentität bzw. ersetzt sie durch fälschbare Header | Hoch | Agent-Gateway terminiert TLS selbst, Proxy nur SNI/TCP-Passthrough; Deployment-Test (aufgenommen 2026-11-30 aus Phase-0-Plan, PoC B) (E-03, Timo 2026-11-30: Proxy nur SNI/TCP-Passthrough, Gateway terminiert mTLS; eigener Port als dokumentierte Alternative) |
| R-022 | Nicht exportierbarer TPM-/CNG-Schlüssel ist mit der Rust-TLS-Bibliothek nicht direkt nutzbar | Hoch | eigener Signier-Adapter auf CNG; PoC D (aufgenommen 2026-11-30) (PoC D: rustls-/rcgen-Adapter mit nicht exportierbarem CNG-Schlüssel auf Windows-Runner nachgewiesen, Software-KSP; am 2026-11-30 auch mit echtem TPM (AMD-fTPM, Platform Crypto Provider) auf physischem PC bestanden) |
| R-023 | Patentbelastete Video-Codecs (z. B. H.264) verursachen Lizenzkosten oder rechtliche Risiken | Mittel | lizenzfreie Codecs (VP8/VP9/AV1) bevorzugen; Bewertung in PoC E (aufgenommen 2026-11-30) (E-08, Timo 2026-11-30: VP9 Standard, VP8 Rückfall, kein H.264) |
| R-024 | PostgreSQL `LISTEN` ist nicht rechtegeschützt: Jede Rolle mit Datenbankzugang kann Benachrichtigungen mitlesen (im PoC Mandanten- und Geräte-IDs neuer Befehle) | Niedrig | Benachrichtigung ohne Inhalt bzw. mit nicht zuordenbarem Token; nur Projektrollen erhalten `CONNECT`; Entscheidung vor Phase 1 (aufgenommen 2026-11-30, PoC C Ende-zu-Ende) (E-14, Timo 2026-11-30: Datenbankzugang nur für Projektrollen, IDs bleiben in der Benachrichtigung) |
| R-025 | Ablaufprüfung im Agent hängt von der Geräteuhr ab; falsche Uhr führt zu abgelehnten oder zu spät ausgeführten Befehlen | Mittel | Server liefert abgelaufene Befehle nie aus (primäre Kontrolle); Uhrzeitabweichung beim Hello messen und melden; PoC D/F (aufgenommen 2026-11-30) |
| R-026 | Ein privilegierter Prozess gibt sich über die Named Pipe als Agent-Dienst aus; die GUI vertraut ihm | Mittel | DACL ohne FILE_CREATE_PIPE_INSTANCE für Benutzer (PoC D); GUI prüft Server-Prozess der Pipe (GetNamedPipeServerProcessId + Dienst); Phase 1 (aufgenommen 2026-11-30) |
| R-027 | Geräte ohne TPM nutzen den Software-Schlüsselspeicher; Schlüssel ist bei Administrator- oder Offline-Zugriff angreifbarer | Mittel | Richtlinie von Timo entschieden 2026-11-30: ohne TPM erlaubt, im Portal sichtbar als „ohne TPM“ markiert; Mandant kann TPM verpflichtend machen. Umsetzung Phase 1 (aufgenommen 2026-11-30, PoC D) |
| R-028 | Fernsteuerung von UAC-Abfragen, Secure Desktop oder Anmeldebildschirm bräuchte einen Helfer im Winlogon-/SYSTEM-Kontext; Fehler dort geben Fernzugriff auf die höchste Ebene | Hoch | Entschieden von Timo 2026-11-30: nicht in 1.0; später als Option (standardmäßig aus, vom Mandanten einschaltbar) erst nach eigenem ADR mit Threat Model. Bis dahin nicht umsetzen; Viewer zeigt „Bestätigung am Gerät erforderlich“; eigenes ADR mit Threat Model vor Phase 1 (aufgenommen 2026-11-30, PoC E) |
| R-029 | Vorkompilierte WASM-Module werden als Maschinencode geladen; ein manipulierter Modul-Cache umgeht die Sandbox | Hoch | Cache nur vom Agent selbst geschrieben, mit Integritätsschutz und an Runtime-Version gebunden, oder kein Cache; Entscheidung vor Phase 1 (aufgenommen 2026-11-30, PoC G) (E-12, Timo 2026-11-30: kein Cache in 1.0) |

## Pflege

Jedes Risiko erhält später Owner, Eintrittswahrscheinlichkeit, Impact, Maßnahmenstatus, Evidence, Rest-Risiko und Review-Datum. Risiken dürfen nicht stillschweigend geschlossen werden.
