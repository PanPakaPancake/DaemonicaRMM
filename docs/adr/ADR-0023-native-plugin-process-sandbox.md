# ADR-0023: Prozess-Sandbox für native Plugins (Windows und Linux)

- Status: Accepted (freigegeben von Timo am 2026-12-05, mit Auflagen siehe unten)
- Datum: 2026-11-30 (vorgeschlagen), 2026-12-05 (freigegeben)
- Entscheider: Projektverantwortlicher
- Bezug: ADR-0012 (Plugin-Architektur), E-10 (native Plugins in 1.0), O-007, R-005, PoC G (`poc/g-plugin-sandbox/`), PoC H (`poc/h-native-sandbox/`)

## Kontext

E-10 legt fest: Native Plugins kommen schon in 1.0. Ein natives Plugin ist ein fertig kompiliertes Programm. Anders als ein WASM-Plugin hat es keine Laufzeit-Sandbox. Die Prozess-Sandbox des Betriebssystems ist damit die **einzige** technische Schutzschicht zwischen Plugin-Code und Gerät. ADR-0012 verlangt bereits, dass native Plugins nur isoliert in eigenen Prozessen laufen. Offen war, wie diese Isolation konkret aussieht und ob sie mit Bordmitteln von Windows und Linux zuverlässig funktioniert (O-007).

PoC H hat das für Windows (GitHub-Actions-Runner) und Linux (Cloud-Container, GitHub-Actions-Runner) mit einem absichtlich bösartigen Test-Plugin geprüft. Ergebnisse: `poc/h-native-sandbox/README.md`.

## Entscheidung

### Gemeinsame Regeln

1. Jedes native Plugin läuft in einem **eigenen Prozess pro Ausführung**, nie im Agent-Dienst, in der GUI oder im Backend.
2. Das Plugin sieht **nur sein eigenes Verzeichnis, und nur lesend**, plus die Systembibliotheken. Schreiben ist nirgends erlaubt. Ergebnisse gehen ausschließlich über stdout an den Agent.
3. Das Plugin hat **kein Netz**. Netzwerkzugriffe laufen über Hostfunktionen des Agents, der Ziel und Mandantenfreigabe prüft (wie bei WASM-Plugins und im Network Collector).
4. Das Plugin darf **keine Kindprozesse** erzeugen. Threads sind erlaubt.
5. Grenzen je Lauf: Speicher, CPU-Zeit, Wanduhr, Ausgabemenge. Bei Überschreitung beendet der Agent den Prozess.
6. Leere Umgebung (Windows: nur `SystemRoot`), keine geerbten Handles oder Dateideskriptoren außer stdin/stdout/stderr.
7. Signatur, Freigabe und Widerruf wie in ADR-0012 und PoC G. Die Sandbox ersetzt diese Prüfungen nicht, sie begrenzt den Schaden, wenn ein freigegebenes Plugin bösartig oder fehlerhaft ist.
8. Jede Schicht ist im Produkt **fest eingeschaltet**. Abschaltbar sind Schichten nur im Testcode (Mutationstests).

### Windows

| Schicht | Einstellung |
| --- | --- |
| Identität | **Less Privileged AppContainer (LPAC)**, eigenes AppContainer-Profil je Plugin, **keine Capabilities** (also kein `internetClient`, kein Zugriff auf Bibliotheken des Benutzers). Integrität „Low“. |
| Dateisystem | Plugin-Verzeichnis erhält per ACL Lesen/Ausführen nur für die SID des Plugin-Containers. |
| Ressourcen | **Job Object**: genau 1 aktiver Prozess, Speicher je Prozess und Job, CPU-Benutzerzeit, harte CPU-Quote (Standard 50 %), alle UI-Beschränkungen, `KILL_ON_JOB_CLOSE`, `DIE_ON_UNHANDLED_EXCEPTION`. Der Prozess ist über `PROC_THREAD_ATTRIBUTE_JOB_LIST` vom ersten Befehl an im Job. |
| Mitigations | kein dynamischer Code, kein Win32k, keine Erweiterungspunkte (Legacy-DLL-Injektion), keine Fremd-Schriftarten, keine Images von Netzlaufwerken oder mit niedriger Integrität, System32 bevorzugt, strikte Handle-Prüfung, DEP/ASLR/SEHOP. |
| Kindprozesse | `PROC_THREAD_ATTRIBUTE_CHILD_PROCESS_POLICY = RESTRICTED` zusätzlich zum Job-Limit. |
| Handles | `PROC_THREAD_ATTRIBUTE_HANDLE_LIST`: nur die drei Pipe-Enden werden vererbt. |

„Nur Microsoft-signierte Images“ (`BLOCK_NON_MICROSOFT_BINARIES`) ist nicht möglich, weil Plugins von Dritten stammen. Stattdessen prüft der Agent die Herausgebersignatur des Plugin-Pakets vor dem Start (ADR-0012).

### Linux

Der Agent startet einen eigenen, einthreadigen **Starter** (`sandbox-launcher`). Der setzt alle Schichten und ersetzt sich per `execve` durch das Plugin. So muss im mehrthreadigen Agent nach `fork` nichts Kompliziertes passieren.

| Schicht | Einstellung |
| --- | --- |
| Namespaces | eigenes Netz (nur abgeschaltetes Loopback), eigenes IPC, eigener Hostname |
| Identität | eigener, unprivilegierter Benutzer (PoC: `nobody`; Produkt: eigener Systembenutzer bzw. dynamische UID je Plugin), keine Zusatzgruppen, keine Capabilities, `NO_NEW_PRIVS` |
| Dateisystem | **Landlock**: Lesen/Ausführen nur im Plugin-Verzeichnis und in den Systembibliotheken, Schreiben nirgends |
| Netz | Landlock: kein TCP-Bind/-Connect; seccomp: nur `AF_UNIX`-Sockets |
| Signale, Sockets | Landlock-Scopes: keine Signale und keine abstrakten Unix-Sockets nach außen (Kernel ab 6.12; ältere Kernel erzwingen den Rest) |
| Systemaufrufe | **seccomp**: Prozesserzeugung, `ptrace`, Mount, Namespaces, Module, BPF, Keyring, `io_uring`, Zeitsetzen u. a. verboten; Speicher nicht zugleich schreib- und ausführbar (W^X) |
| Ressourcen | rlimits: Adressraum, CPU-Zeit, Dateien, Dateigröße, kein Core-Dump, kein `mlock` |

Im Produkt kommen eine cgroup (systemd-Scope mit `MemoryMax`, `CPUQuota`, `TasksMax`) und eine dynamische UID je Plugin dazu. Beides wurde im PoC nicht umgesetzt (siehe unten).

### Mindestanforderungen an die Zielsysteme

- Windows 10 1709 / Server 2019 oder neuer (LPAC, Job-Liste beim Prozessstart). Ältere Systeme führen **keine** nativen Plugins aus; der Agent meldet das im Portal.
- Linux mit Landlock (Kernel ab 5.13, mit Netzregeln ab 6.7) und seccomp. Ist Landlock nicht aktiv, führt der Agent **keine** nativen Plugins aus und meldet das. WASM-Plugins sind davon nicht betroffen.

## Alternativen

| Alternative | Bewertung |
| --- | --- |
| Native Plugins nur mit eingeschränktem Token (Low Integrity), ohne AppContainer | Low Integrity verhindert Schreiben, aber nicht Lesen von Benutzerdaten und nicht das Netz. Zu schwach. |
| Normaler AppContainer statt LPAC | Sieht alles, was für „ALL APPLICATION PACKAGES“ freigegeben ist (z. B. Teile der Registry und von Programmverzeichnissen). LPAC ist strenger und funktionierte im PoC ohne Mehraufwand. |
| Windows Sandbox / Hyper-V-Isolation | Stärkere Grenze, aber nicht auf allen Editionen, hoher Ressourcenbedarf, Start in Sekunden. Für Plugins im Minutentakt ungeeignet. |
| Linux: nur rlimit, Benutzerwechsel, `NO_NEW_PRIVS` (Stand PoC G) | Benutzerdaten mit Leserechten für alle (`/etc`, `/home` mit 0755) und das Netz blieben offen. Zu schwach für native Plugins. |
| Linux: bubblewrap oder firejail | Zusätzliche Programme mit eigener Angriffsfläche und eigenen Updates; firejail ist setuid. Die nötigen Kernel-Funktionen lassen sich direkt nutzen. |
| Linux: seccomp als Erlaubnisliste | Strenger, aber für beliebige native Plugins (verschiedene Sprachen und Laufzeiten) kaum pflegbar. Später prüfen, z. B. als Option je Plugin mit vom Herausgeber deklarierter Liste. |
| Keine nativen Plugins in 1.0 | Von Timo mit E-10 verworfen. |

## Konsequenzen

- Native Plugins brauchen eine Schnittstelle über stdin/stdout (JSON, größenbegrenzt) und Hostfunktionen über diese Pipe. Direkter Datei- und Netzzugriff ist nicht möglich. Das muss im Plugin-SDK und in der Herausgeber-Dokumentation stehen.
- Plugins, die mehr brauchen (z. B. eine Datei schreiben, ein Gerät öffnen), bekommen dafür eigene, freigabepflichtige Capabilities. Jede Capability öffnet genau eine Ausnahme in der Sandbox und braucht vorher ein eigenes Review. Für 1.0 gibt es keine solche Capability.
- Native Plugins sind unter Windows Hintergrundprogramme ohne Konsole (`DETACHED_PROCESS`); sonst startet Windows `conhost.exe` im selben Job und das Prozesslimit greift.
- Der Agent-Dienst muss unter Linux als root laufen (Namespaces, Benutzerwechsel). Das ist für den Agent ohnehin vorgesehen (ADR-0009).
- Startkosten je Ausführung: Zusatz durch die Sandbox ca. 2 ms unter Windows und 1,5–3 ms unter Linux (Messwerte im PoC-README). Für Sensoren im Minutentakt unkritisch.
- Landlock- und seccomp-Unterstützung hängt vom Kernel ab. Der Agent prüft beim Start, was wirksam ist, und meldet es dem Server. Der Server zeigt Geräte an, auf denen native Plugins nicht laufen dürfen.

## Sicherheit / Datenschutz / Kosten

- Alle Mechanismen sind Bordmittel von Windows und Linux. Neue Abhängigkeiten nur im Linux-Starter: `landlock` (MIT/Apache-2.0) und `seccompiler` (Apache-2.0, aus dem Firecracker-Projekt), dazu `windows-sys` (MIT/Apache-2.0) und `libc` (MIT/Apache-2.0). Keine Kosten, keine Netzwerkverbindungen.
- Restrisiken (mit der Freigabe des ADR nicht ausdrücklich akzeptiert; sie bleiben in R-005 offen und brauchen eine eigene Entscheidung durch Timo):
  - **Kernel- oder Windows-Lücken** in den Sandbox-Mechanismen selbst. Gegenmaßnahme: Betriebssystem-Updates; native Plugins nur von freigegebenen Herausgebern.
  - **Linux-seccomp als Verbotsliste**: Ein unbekannter oder neuer Systemaufruf ist erlaubt, bis er auf der Liste steht.
  - **W^X unter Linux unvollständig**: Erst schreiben und später per `mprotect` ausführbar machen wird nicht verhindert (nur gleichzeitiges W+X).
  - **Seitenkanäle** (Spectre u. Ä.) sind nicht untersucht.
  - **Lesen von Systembibliotheken** ist erlaubt und nötig. Darüber gibt es keine Geheimnisse, aber Versionsinformationen.

## Tests / Evidence / Review-Datum

- PoC H: je 17 Tests unter Windows (Server 2025) und Linux (Kernel 6.18 und 7.0) mit bösartigem Test-Plugin, darunter Mutationstests je Schicht; alle grün. Ergebnisse und `NOT RUN`-Liste in `poc/h-native-sandbox/README.md`.
- **Auflagen der Freigabe (vor der Umsetzung im Produkt, jeweils mit Tests):** Erlaubnisliste für seccomp bewerten; cgroup-Grenzen und dynamische UID umsetzen und testen; Test auf Windows 10 Pro und Windows Server 2019/2022 als SYSTEM-Dienst (PoC lief als Administrator auf dem Runner).
- Freigabe: Timo, 2026-12-05.
- Review: bei jedem neuen Capability-Vorschlag für native Plugins, spätestens vor Release 1.0.
