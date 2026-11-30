# PoC G – Plugin-Sandbox (WASM im Rust-Agent, isolierter Prozess)

**Status:** abgeschlossen für den geplanten Umfang (Studie plus kleiner Prototyp).
**Bezug:** ADR-0012 (Accepted direction, Sandbox-PoCs offen), O-006, O-007, R-005, PLUGIN_ARCHITECTURE.md, SECURITY_BASELINE.md Abschnitt 9, CLAUDE.md Abschnitt 8.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

ADR-0012 legt fest: WASM ist der Standard für Plugins, native Plugins laufen nur in isolierten Prozessen, und kein Plugin läuft im privilegierten Agent- oder Backend-Prozess. Jedes Plugin braucht eine Herausgebersignatur und eine lokale Freigabe. Capabilities sind default-deny, mit Grenzen für Laufzeit, Speicher, CPU und Netz.

Offen war, ob sich das mit einer freien WASM-Runtime praktisch umsetzen lässt. Dazu gehören folgende Fragen:

- Hält die Sandbox typische Angriffe auf?
- Wie teuer ist die Ausführung?
- Was braucht es zusätzlich auf Betriebssystemebene?

## 2. Aufbau

```
Agent (privilegiert)                      plugin-host (eigener Prozess)
  verify(): Signatur, Freigabe,             eingeschränkt: eigener Benutzer (nobody),
  Widerruf, Manifest, Ziel,                 Adressraum-, CPU-, Datei-Limit,
  Capabilities, Grenzen                     NO_NEW_PRIVS, leere Umgebung
        │                                         │
        └── run_isolated() ── stdin: Auftrag ───► run_in_sandbox(): wasmtime
            Timeout, Kill                          Fuel, Epoch-Wanduhr, Speicher,
            ◄── stdout: Ergebnis (max. 1 MiB) ──   Stack, Ausgabegrenze, kein WASI
```

- **Paket** (`src/lib.rs`): Manifest (JSON), WASM-Code, Herausgeber, Ed25519-Signatur. Die Signatur deckt den SHA-256 von Manifest **und** Code ab, mit Domänentrennung. Eine nachträglich eingetragene Capability macht die Signatur also ungültig.
- **Vertrauen** (`TrustStore`): bekannte Herausgeberschlüssel, gesperrte Herausgeber, lokal freigegebene Paket-Digests, gesperrte Digests. Die Freigabe gilt genau für eine Version mit genau diesen Capabilities.
- **Host-Richtlinie** (`HostPolicy`): Ausführungsziel (Endpoint, Server, Network Collector), erlaubte Capabilities je Ziel, Obergrenzen. Ein Plugin kann nicht mehr anfordern, als das Ziel erlaubt. Ein Plugin für „server“ läuft nicht auf einem Endpoint.
- **Host-Schnittstelle:** nur drei Funktionen im Modul `daemonica`: `log` (Capability `log`), `emit_metric` (`metrics`), `hostname` (`device.hostname`). Gelinkt werden nur die freigegebenen. Jeder andere Import wird vor der Instanziierung abgelehnt, auch WASI.
- **Grenzen in der Sandbox:**
  - Fuel (Anzahl Anweisungen);
  - Wanduhr (Epoch alle 10 ms);
  - Speicher (StoreLimits, Wachstum über die Grenze ist ein Trap);
  - Stack 256 KiB;
  - Ausgabemenge;
  - eine Instanz, ein Speicher, eine Tabelle.
- **Prozessisolation** (`run_isolated`, `src/bin/plugin-host.rs`): Der Agent startet für jede Ausführung einen Kindprozess. Unter Linux wird vor dem Start Folgendes gesetzt:
  - `RLIMIT_AS`, `RLIMIT_CPU`, `RLIMIT_NOFILE`, `RLIMIT_CORE=0`;
  - `PR_SET_NO_NEW_PRIVS`;
  - Wechsel auf den Benutzer `nobody`, wenn der Agent als root läuft;
  - leere Umgebung.

  Der Agent beendet den Prozess nach einem Timeout. Absturz oder Hänger des Kindprozesses betreffen den Agent nicht.

## 3. Technologien und Abhängigkeiten

| Komponente | Version | Lizenz | Rolle |
| --- | --- | --- | --- |
| wasmtime (nur `cranelift`, `runtime`, `std`, `wat`) | 50.0.3 | Apache-2.0 WITH LLVM-exception | WASM-Runtime (Bytecode Alliance) |
| ed25519-dalek | 3.0.0 | BSD-3-Clause | Herausgebersignatur |
| sha2 | 0.10.9 | MIT/Apache-2.0 | Digest |
| serde, serde_json, hex, libc | aktuell | MIT/Apache-2.0 | Hilfsbibliotheken |
| wat | 1.x | Apache-2.0 WITH LLVM-exception | nur Test: Plugins im Textformat |

Insgesamt 129 Crates, alle mit Lizenzangabe. Die Lizenzen sind ausschließlich permissiv: MIT, Apache-2.0 (auch mit LLVM-Ausnahme), BSD-2/3-Clause, Zlib, Unlicense, Unicode-3.0. Alle sind mit AGPL-3.0-only vereinbar. Es gibt keine kostenpflichtigen Dienste und keine Netzwerkverbindungen. Ausgeschaltet sind WASI, Component Model, Threads, GC, Cache und Profiling, damit weniger Code geladen wird und weniger angreifbar ist.

wasmtime 50.0.3 ist ein Patch-Release vom 2026-11-19. Bei einer Sandbox-Runtime sind Sicherheits-Patches wichtiger als eine Mindestwartezeit, deshalb ist die neueste Patch-Version der Reihe gewählt.

## 4. Ausführen

Voraussetzung: Rust (stable). Es wird keine Datenbank und kein Docker benötigt. Im Ordner `poc/g-plugin-sandbox`:

```powershell
cargo test -- --nocapture
```

Die Prozessgrenzen (rlimit, Benutzerwechsel) gibt es nur unter Linux. Unter Windows laufen die Sandbox-Tests ohne diese Grenzen, und zwei Tests entfallen, siehe Abschnitt 7.

## 5. Ergebnisse (2026-11-30)

Umgebung: Linux-Cloud-Container mit 4 Kernen, Rust 1.97.0, Debug-Build. Agent als root, Kindprozess als `nobody`.

| Test | Prüft | Ergebnis |
| --- | --- | --- |
| `good_plugin_runs_isolated_with_granted_capabilities` | Plugin mit `log`, `metrics`, `device.hostname` läuft im Kindprozess; Kindprozess läuft als UID 65534, nicht als root | PASS |
| `infinite_loop_stops_at_fuel_limit` | Endlosschleife stoppt am Fuel-Limit (nach 75 ms) | PASS |
| `wall_clock_limit_stops_plugin_with_enough_fuel` | bei praktisch unbegrenztem Fuel greift die Wanduhr (200 ms Limit, Abbruch nach 241 ms) | PASS |
| `memory_bomb_is_stopped` | Wachstum auf 64 MiB bei erlaubten 2 MiB → Trap | PASS |
| `oversized_initial_memory_is_refused` | Modul mit 64 MiB Startspeicher → abgelehnt | PASS |
| `deep_recursion_hits_stack_limit` | unendliche Rekursion → Stack-Grenze, kein Absturz | PASS |
| `wasi_and_unknown_imports_are_refused` | Import von `path_open`, `sock_accept`, `env::system` → abgelehnt vor dem Start | PASS |
| `import_without_capability_is_refused` | Hostfunktion ohne freigegebene Capability → abgelehnt | PASS |
| `out_of_bounds_pointer_traps_without_harming_host` | Plugin übergibt Zeiger außerhalb seines Speichers → Fehler; nächstes Plugin läuft normal | PASS |
| `output_flood_is_limited` | Plugin flutet das Log → Ausgabegrenze | PASS |
| `plugin_error_code_is_reported` | Fehlercode und `unreachable` werden als Fehler gemeldet | PASS |
| `signature_approval_and_revocation` | verändertes WASM, nachträglich erweitertes Manifest, fremder Schlüssel, unbekannter Herausgeber, nicht freigegeben, Paket gesperrt, Herausgeber gesperrt → jeweils abgelehnt | PASS |
| `target_capability_and_limit_policy` | falsches Ausführungsziel, nicht erlaubte Capability (`net.connect`), überhöhte Grenzen, unbekanntes Manifest-Feld (`run_as`) → abgelehnt | PASS |
| `oversized_package_is_refused_before_parsing` | Paket > 4 MiB → abgelehnt, bevor etwas geparst wird | PASS |
| `crashing_host_process_does_not_take_down_caller` | Kindprozess stürzt ab (zu kleiner Adressraum, SIGSEGV) → Fehler beim Aufrufer, der weiterläuft; nächster Lauf klappt | PASS |
| `hanging_host_process_is_killed` | Kindprozess hängt länger als das Prozess-Timeout (300 ms) → Aufrufer beendet ihn | PASS |
| `many_runs_measure_overhead` | Kosten pro Ausführung | PASS |

**Kosten pro Ausführung** (kleines Plugin, inklusive Kompilieren, Debug-Build):

| Weg | Zeit |
| --- | --- |
| isoliert (Prozessstart, Kompilieren, Ausführen) | ca. 40 ms |
| im selben Prozess (nur zum Vergleich, im Produkt nicht vorgesehen) | ca. 33 ms |

Der Prozessstart kostet also nur wenige Millisekunden. Den größten Teil der Zeit braucht das Kompilieren.

**Mutationstests** (jeweils Schutz entfernt, Test muss fehlschlagen):

| Entfernt | Ergebnis |
| --- | --- |
| Signaturprüfung | `signature_approval_and_revocation` schlägt fehl |
| Ausgabegrenze | `output_flood_is_limited` schlägt fehl |
| Benutzerwechsel im Kindprozess | `good_plugin_runs_isolated…` schlägt fehl |

Geprüft wurden außerdem `cargo clippy --all-targets -- -D warnings` und `cargo fmt`, beide ohne Befund.

## 6. Studie

### 6.1 WASM-Runtime (O-006)

| Runtime | Sprache | Lizenz | Bewertung |
| --- | --- | --- | --- |
| **wasmtime** | Rust | Apache-2.0 + LLVM-Ausnahme | **Empfehlung für Agent und Collector.** Fuel, Epoch-Unterbrechung und Ressourcenlimits sind eingebaut. Bytecode Alliance mit Sicherheitsprozess, regelmäßigen Releases und Fuzzing. Component Model für eine typisierte Schnittstelle (WIT) verfügbar. |
| wasmer | Rust | MIT | Funktional ähnlich. Die Projektsteuerung liegt bei einer einzelnen Firma, und die Funktionen sind stärker an deren Plattform gebunden. Kein Vorteil gegenüber wasmtime. |
| wasmi | Rust | MIT/Apache-2.0 | Interpreter: kein JIT und damit weniger komplexer Code, dafür langsamer. Sinnvoll als Rückfall, wenn JIT-Code auf einem Ziel verboten ist. |
| **wazero** | Go | Apache-2.0 | **Empfehlung für Server-Plugins im Go-Backend**, ohne cgo. Bietet Speicherlimits und Abbruch über Context. Fuel gibt es nicht, deshalb im eigenen Prozess mit Zeitlimit ausführen. Nicht im PoC getestet. |

**Empfehlung zur Schnittstelle:** Für 1.0 ist das Component Model mit WIT zu prüfen. Es liefert typisierte Funktionen statt Zeigern und Längen, aus denen sich SDKs für Rust, Go und weitere Sprachen generieren lassen. Der PoC nutzt bewusst die einfachste Form, also Zeiger und Länge. Die Prüfungen auf Bereichsgrenzen und Ausgabemengen gelten in beiden Formen.

### 6.2 Prozess-Sandbox je Betriebssystem (O-007)

Die WASM-Sandbox ist die erste Schicht und der Prozess die zweite. Eine Lücke in der Runtime soll höchstens einen Prozess ohne Rechte erreichen. Native Plugins haben nur die Prozessschicht und brauchen deshalb die strengere Variante.

| Ziel | Windows | Linux |
| --- | --- | --- |
| Benutzer | eigener Prozess mit **AppContainer** oder **LPAC** (Less Privileged AppContainer), ohne Capabilities; alternativ eingeschränktes Token mit niedriger Integritätsstufe | eigener Systembenutzer je Plugin-Klasse, nicht root |
| Ressourcen | **Job Object**: Speicher-, CPU- und Prozessanzahl-Limit, `KILL_ON_JOB_CLOSE`, keine Kindprozesse | `systemd-run --scope` bzw. eigene Unit mit `MemoryMax`, `CPUQuota`, `TasksMax`; im PoC rlimit |
| Dateisystem | AppContainer sieht nur freigegebene Pfade | `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, Landlock |
| Netz | AppContainer ohne `internetClient`; Netzzugriff nur über Hostfunktionen des Agents | `PrivateNetwork=yes` oder seccomp ohne `socket`; Netz nur über Hostfunktionen |
| Systemaufrufe | Prozess-Mitigations-Policies: kein dynamischer Code für native Plugins, nur signierte Images, kein Win32k für Hintergrundprozesse | seccomp-Filter, `NoNewPrivileges=yes` (im PoC `PR_SET_NO_NEW_PRIVS`) |

Bei WASM-Plugins braucht der Kindprozess unter Windows `dynamic code`, weil wasmtime JIT-Code erzeugt. Die Mitigation „kein dynamischer Code“ gilt deshalb nur für native Plugins. Sie ist auch möglich, wenn WASM vorab im Agent kompiliert und nur geladen wird. Das ist zu prüfen.

**Network Collector:** Plugins öffnen keine eigenen Sockets. SNMP, ICMP und Ähnliches laufen über Hostfunktionen. Der Collector prüft dabei, ob das Ziel in den für den Mandanten freigegebenen Netzen liegt. So bleibt die Netzfreigabe beim Host und nicht beim Plugin, wie beim TURN-Relay in PoC E.

### 6.3 Signatur, Freigabe und Widerruf

- **Ed25519** für Herausgebersignaturen, wie im PoC. Kurze Schlüssel und Signaturen, deterministisch, keine Parameterwahl.
- Die Signatur deckt **Manifest und Code** gemeinsam ab. Die lokale Freigabe gilt für genau diesen Digest. Ein Update ist ein neuer Digest und braucht eine neue Freigabe. Ob Updates desselben Herausgebers ohne neue Capabilities automatisch freigegeben werden dürfen, ist eine Produktentscheidung.
- **Widerruf** auf drei Ebenen: Paket-Digest, Herausgeberschlüssel und Plugin-Name. Der Server verteilt Sperrlisten an Agents über den bestehenden Befehlskanal (PoC B/C), und der Agent prüft vor **jeder** Ausführung.
- **Herausgeberschlüssel:** Für 1.0 reicht ein lokales Repository mit von der Installation gepflegten Herausgeberschlüsseln. Rotation erfolgt durch einen neuen Schlüssel, den der alte Schlüssel signiert. Für einen späteren Marketplace ist Sigstore oder TUF zu prüfen. Beide sind frei, verursachen aber externe Verbindungen und sind deshalb nur optional.
- **SBOM:** Jedes Paket bringt eine SBOM (CycloneDX oder SPDX) mit. Das lokale Repository prüft Lizenzen und bekannte Schwachstellen beim Hochladen.

### 6.4 Skriptbasierte Sensoren (PowerShell)

Skripte sind keine WASM-Plugins. Sie laufen in PowerShell mit den Rechten, die der Agent ihnen gibt. Empfehlung für 1.0:

- Standard ist ein **Benutzer ohne Adminrechte**. SYSTEM gibt es nur für Sensoren, die das ausdrücklich verlangen und so freigegeben sind.
- Skripte sind wie Plugins signiert oder per Digest freigegeben.
- Sie laufen im Job Object mit Zeit- und Speicherlimit.
- Die Ausgabe ist strukturiert (JSON) und in der Größe begrenzt.
- Skripte haben keinen Zugriff auf die Schlüssel des Agents.

Das deckt sich mit CLAUDE.md Abschnitt 8: kein generisches `run_shell`/`execute_powershell` aus Workflows. Ein Sensor-Skript ist eine registrierte, freigegebene Einheit und kein frei eingegebener Befehl.

## 7. Befunde

1. **Fuel allein reicht nicht, Wanduhr allein auch nicht.** 500 Mio. Anweisungen waren in etwa 0,3 s verbraucht. Fuel ist planbar und unabhängig von der Rechnerlast. Die Wanduhr fängt Wartezeiten in Hostfunktionen ab. Das Prozess-Timeout ist die letzte Schicht. Alle drei sind umgesetzt und getestet.
2. **Speicherreservierung und Prozesslimit vertragen sich nicht ohne Einstellung.** wasmtime reserviert normalerweise mehrere GiB virtuellen Adressraum je Speicher. Mit `RLIMIT_AS` startet der Prozess dann nicht. Lösung im PoC: kleine Reservierung (64 MiB) mit expliziten Bereichsprüfungen. Das kostet etwas Leistung, wurde aber nicht gemessen.
3. **Default-deny auf Import-Ebene ist eindeutig.** Ein Plugin, das eine nicht freigegebene Funktion importiert, wird vor dem Start mit klarer Meldung abgelehnt. Es scheitert nicht erst zur Laufzeit.
4. **Kompilieren dominiert die Kosten** (ca. 30 ms je Lauf). Für häufige Sensoren lohnt ein Cache vorkompilierter Module. Vorkompilierter Code wird aber ungeprüft als Maschinencode geladen. Der Cache darf deshalb nur vom Agent selbst geschrieben werden und braucht einen Integritätsschutz (neu R-029).
5. **Sicherheitsupdates der Runtime sind Pflicht.** wasmtime hatte in der Vergangenheit Lücken bis hin zum Ausbruch aus der Sandbox. Die Runtime muss mit dem Agent zeitnah aktualisiert werden. Der Agent-Update-Prozess ist damit Teil der Plugin-Sicherheit (R-005).

## 8. Grenzen und offene Fragen

- **Keine Prozess-Sandbox unter Windows umgesetzt.** AppContainer, LPAC und Job Object sind nur beschrieben, nicht getestet. Die beiden Prozesstests (Absturz, Hänger) und der Benutzerwechsel laufen nur unter Linux. Das Prozess-Timeout im Code funktioniert auch unter Windows, ist dort aber nicht geprüft.
- **Keine seccomp-, Landlock- oder systemd-Härtung** im PoC, nur rlimit, NO_NEW_PRIVS und Benutzerwechsel.
- **Kein Component Model / WIT** und kein SDK getestet. Die Testplugins sind im WASM-Textformat geschrieben.
- **Kein Server-Ziel (Go, wazero)** und kein Collector getestet.
- **Nicht untersucht:** Seitenkanäle (Spectre), Kompilier-Bomben (sehr große oder verschachtelte Module, nur die Paketgröße ist begrenzt), Leistung bei vielen gleichzeitigen Plugins.
- **Nicht ausgeführt (`NOT RUN`):** cargo-audit, cargo-deny, Secret-Scanner, Fuzzing, Test unter Windows, Release-Build-Messungen.
