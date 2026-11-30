# PoC H – Prozess-Sandbox für native Plugins (Windows und Linux)

**Status:** abgeschlossen für den geplanten Umfang.
**Bezug:** E-10 (native Plugins in 1.0), ADR-0012, ADR-0023 (Vorschlag aus diesem PoC), O-007, R-005, PoC G (`poc/g-plugin-sandbox/`), CLAUDE.md Abschnitt 8.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

Timo hat mit E-10 entschieden: Native Plugins kommen schon in 1.0. Ein natives Plugin ist ein fertig kompiliertes Programm. Es hat keine WASM-Sandbox, die Prozess-Sandbox des Betriebssystems ist also die **einzige** technische Schutzschicht. PoC G hat für WASM-Plugins nur einen einfachen Kindprozess unter Linux gebaut; Windows (AppContainer, Job Object) war nur beschrieben.

Offen war:
- Lässt sich ein natives Plugin unter Windows und Linux mit Bordmitteln so einsperren, dass es keine Dateien des Geräts lesen, nichts schreiben, nicht ins Netz und keine weiteren Programme starten kann?
- Bleibt es dabei funktionsfähig (Threads, Ein- und Ausgabe)?
- Was kostet der Start?

## 2. Aufbau

```
Agent-Dienst (Windows: SYSTEM, Linux: root)
  │  stdin: Auftrag            stdout/stderr: Ergebnis (begrenzt)
  ▼
Windows: CreateProcessW mit Attributliste ──► Plugin (LPAC, Job Object, Mitigations)
Linux:   sandbox-launcher ── setzt Schichten ── execve ──► Plugin
```

**Test-Plugin** (`src/test_plugin.rs`): ein absichtlich bösartiges Programm. Jeder Modus versucht etwas Verbotenes und meldet `RESULT <name> allowed|denied`: Datei lesen, Datei schreiben, TCP-Verbindung, UDP-Paket, Kindprozess, Speicherbombe, Endlosschleife, Endlos-Schlaf, Ausgabeflut, ausführbaren Speicher anlegen, den Agent debuggen (Linux), Registry schreiben (Windows).

**Windows** (`src/windows.rs`):

| Schicht | Umsetzung |
| --- | --- |
| Identität | eigenes AppContainer-Profil je Plugin, **LPAC** (`ALL_APPLICATION_PACKAGES_OPT_OUT`), **keine Capabilities** |
| Dateien | das Plugin-Verzeichnis bekommt Lesen/Ausführen für genau diese AppContainer-SID |
| Job Object | 1 aktiver Prozess, Speicher je Prozess und Job (128 MiB), CPU-Benutzerzeit, harte CPU-Quote 50 %, alle UI-Sperren, `KILL_ON_JOB_CLOSE`, `DIE_ON_UNHANDLED_EXCEPTION`; der Prozess ist über die Job-Liste vom ersten Befehl an im Job |
| Mitigations | kein dynamischer Code, kein Win32k, keine Erweiterungspunkte, keine Fremd-Schriften, keine Images von Netzlaufwerken oder mit niedriger Integrität, System32 bevorzugt, strikte Handle-Prüfung, DEP, ASLR, SEHOP |
| Kindprozesse | `CHILD_PROCESS_RESTRICTED` (zusätzlich zum Job-Limit) |
| Handles, Umgebung | nur die drei Pipe-Enden werden vererbt; Umgebung nur `SystemRoot`, `TEMP`, `TMP`, `LOCALAPPDATA` (die drei Pfade biegt Windows in den AppContainer-Ordner um) |
| Konsole | `DETACHED_PROCESS`: keine Konsole, also kein `conhost.exe` |

**Linux** (`src/linux.rs`, Starter `src/launcher.rs`):

| Schicht | Umsetzung |
| --- | --- |
| Starter | eigener, einthreadiger Prozess; setzt alles und ersetzt sich per `execve` durch das Plugin (im mehrthreadigen Agent wäre das nach `fork` nicht sicher) |
| Namespaces | eigenes Netz (nur abgeschaltetes Loopback), IPC, Hostname |
| Ressourcen | rlimits: Adressraum (128 MiB), CPU-Zeit, 32 Dateien, Dateigröße, kein Core, kein `mlock` |
| Identität | `nobody` (Produkt: eigener Benutzer je Plugin), keine Zusatzgruppen, keine Capabilities, `NO_NEW_PRIVS`; prüft, dass der Rückweg zu root scheitert |
| Landlock | Lesen/Ausführen nur im Plugin-Verzeichnis und in `/lib*`, `/usr/lib*`, `/etc/ld.so.cache`; Schreiben nirgends; kein TCP-Bind/-Connect; keine Signale und abstrakten Unix-Sockets nach außen |
| seccomp | verboten: neue Prozesse (`clone` ohne `CLONE_THREAD`, `fork`, `vfork`; `clone3` → `ENOSYS`, damit glibc auf `clone` zurückfällt), `ptrace`, Mount, Namespaces, Module, BPF, Keyring, `io_uring`, Zeitsetzen u. a.; Sockets nur `AF_UNIX`; kein Speicher, der zugleich schreib- und ausführbar ist |
| sonstiges | alle geerbten Dateideskriptoren ab 3 geschlossen, leere Umgebung, eigene Sitzung |

Gemeinsam: Wanduhr (Standard 10 s), Ausgabegrenze (Standard 1 MiB je Kanal) – bei Überschreitung beendet der Agent den Prozess.

**Mutationstests:** Jede Schicht lässt sich **nur im Testcode** abschalten (`SandboxConfig::disabled`). Ein Test schaltet eine Schicht ab und prüft, dass der Angriff dann gelingt. So ist belegt, dass der Test die Schicht wirklich prüft und nicht zufällig aus einem anderen Grund grün ist. Für Netz und Kindprozesse prüfen die Tests außerdem, dass **jede Schicht allein** den Angriff aufhält.

## 3. Technologien und Abhängigkeiten

| Komponente | Version | Lizenz | Rolle |
| --- | --- | --- | --- |
| windows-sys | 0.101.0 | MIT oder Apache-2.0 | Windows-API (nur Windows) |
| landlock | 0.4.8 | MIT oder Apache-2.0 | Landlock-Regeln (nur Linux) |
| seccompiler | 0.5.0 | Apache-2.0 | seccomp-Filter, aus dem Firecracker-Projekt (nur Linux) |
| libc | 0.2.191 | MIT oder Apache-2.0 | Systemaufrufe (Unix) |
| transitiv: enumflags2, thiserror, windows-link u. a. | siehe `Cargo.lock` | MIT oder Apache-2.0 | |

Alle Lizenzen sind permissiv und mit AGPL-3.0-only vereinbar. Keine Kosten, keine Netzwerkverbindungen, keine Telemetrie. Alle Schutzmechanismen sind Bordmittel der Betriebssysteme.

## 4. Ausführen

Linux (als root, wie der Agent-Dienst):

```sh
cd poc/h-native-sandbox
sudo -E env "PATH=$PATH" cargo test -- --nocapture --test-threads=1
```

Windows: Der Workflow `.github/workflows/poc-h-native-sandbox.yml` baut und testet auf einem kostenlosen GitHub-Runner (Windows und Linux). Lokal mit Rust in PowerShell:

```powershell
cd poc\h-native-sandbox
cargo test -- --nocapture --test-threads=1
```

## 5. Ergebnisse (2026-11-30)

Umgebungen:
- **Windows:** GitHub-Runner `windows-latest`, Windows Server 2025 Datacenter (Build 26100), Rust 1.100.1, Test als Administrator.
- **Linux A:** GitHub-Runner `ubuntu-latest`, Kernel 7.0 (Azure), Landlock-ABI 8, Rust 1.100.1, Test als root.
- **Linux B:** Cloud-Container, Kernel 6.18, Landlock-ABI 7, Rust 1.97.0, Test als root.

Alle Tests grün: Windows 17 von 17, Linux 17 von 17 (auf A und B).

| Angriff des Test-Plugins | Windows | Linux | Mutationstest (Schicht aus → Angriff gelingt) |
| --- | --- | --- | --- |
| Geheime Datei neben dem Plugin-Verzeichnis lesen (unter Linux absichtlich für alle lesbar, `0644`) | verweigert | verweigert | ohne AppContainer bzw. ohne Landlock lesbar ✔ |
| Systemdateien lesen (Linux `/etc/hostname`, `/etc/passwd`, `/proc/1/environ`; Windows `NTUSER.DAT`, `sshd_config`) | verweigert | verweigert | – |
| Datei schreiben (Temp-Ordner, eigenes Plugin-Verzeichnis) | verweigert | verweigert | – |
| Datei lesen, die nur für „ALL APPLICATION PACKAGES“ freigegeben ist | verweigert (LPAC) | – | ohne LPAC lesbar ✔ |
| TCP zu einem Dienst auf `127.0.0.1` | verweigert (Winsock startet nicht) | verweigert | Windows ohne AppContainer verbunden ✔; Linux: Namespace allein, Landlock allein und seccomp allein halten jeweils auf, ohne alle drei verbunden ✔ |
| TCP ins Internet (`1.1.1.1:443`) | verweigert | (durch Loopback-Test abgedeckt) | – |
| UDP-Paket an `127.0.0.1` | kommt nicht an | kommt nicht an | Linux ohne Namespace und seccomp kommt an ✔ |
| Kindprozess starten (`cmd.exe` bzw. `/bin/sh`) | verweigert | verweigert | Windows: Mitigation allein und Job-Limit allein halten auf, ohne beide (und ohne AppContainer) startet er ✔; Linux: seccomp allein und Landlock allein halten auf, ohne beide startet er ✔ |
| Ausführbaren Speicher anlegen (RWX) | verweigert (`ERROR_DYNAMIC_CODE_BLOCKED`) | verweigert (seccomp) | ohne Mitigation bzw. seccomp gelingt es ✔ |
| Registry `HKCU` schreiben | verweigert | – | – |
| Den Agent debuggen (`ptrace` auf den Elternprozess) | – | verweigert | – |
| 1 GiB Speicher belegen (Grenze 128 MiB) | stoppt bei 112 MiB, Spitze laut Job Object 113 MiB | stoppt bei 112 MiB | – |
| Endlosschleife (CPU-Grenze 1 s) | beendet nach 1,8 s (`STATUS_QUOTA_EXCEEDED`) | beendet nach 1,0 s (`SIGXCPU`) | – |
| Endlos-Schlaf (Wanduhr 0,8 s) | vom Agent beendet | vom Agent beendet | – |
| Ausgabeflut (Grenze 64 KiB) | vom Agent beendet, höchstens 64 KiB gelesen | dto. | – |
| Threads (4 Stück) | funktionieren | funktionieren | – |
| Identität | AppContainer, Integrität „Low“ (`0x1000`), dynamischer Code, Win32k und Kindprozesse gesperrt | UID/GID 65534, `NO_NEW_PRIVS`, seccomp aktiv, eigener Hostname, Landlock „FullyEnforced“ | – |
| Umgebung | nur die vier erlaubten Variablen, keine aus dem Agent | leer | – |

**Startkosten** (30 Läufe, kleines Plugin, Debug-Build, Median):

| | mit Sandbox | ohne Sandbox | Zusatz |
| --- | --- | --- | --- |
| Windows (Runner) | 9,5 ms | 7,3 ms | ≈ 2 ms |
| Linux A (Runner) | 2,2 ms | 0,6 ms | ≈ 1,6 ms |
| Linux B (Container) | 4,5 ms | 1,4 ms | ≈ 3 ms |

Windows misst dabei jedes Mal auch das Anlegen bzw. Nachschlagen des AppContainer-Profils und das Setzen der Verzeichnis-ACL. Im Produkt passiert beides einmal bei der Installation des Plugins.

## 6. Befunde

1. **Beide Betriebssysteme reichen mit Bordmitteln.** Alle Angriffe des Test-Plugins scheitern; jede getestete Schicht ist durch einen Mutationstest belegt. Für Netz und Kindprozesse hält jede Schicht allein.
2. **Windows: Umgebung für AppContainer.** Mit einer leeren Umgebung (nur `SystemRoot`) scheitert `CreateProcessW` mit `ERROR_ENVVAR_NOT_FOUND`. Windows braucht `LOCALAPPDATA` (und biegt `TEMP`, `TMP`, `LOCALAPPDATA` auf den Ordner des AppContainers um). Der Agent übergibt deshalb genau diese vier Variablen und sonst nichts.
3. **Windows: keine Konsole.** Ein Konsolenprogramm startet unter Windows zusätzlich `conhost.exe` – im selben Job. Das Limit „1 Prozess“ lässt den Start dann mit `STATUS_DLL_INIT_FAILED` scheitern. Lösung: `DETACHED_PROCESS`. Native Plugins sind damit Hintergrundprogramme ohne Konsole und ohne Fenster.
4. **Windows: Winsock startet im LPAC nicht.** Die Rust-Standardbibliothek bricht dann beim ersten Netzwerkaufruf mit einem Panic ab (`WSAStartup` → 10107). Für die Sandbox ist das gewollt; das Plugin-SDK muss es aber abfangen und eine klare Fehlermeldung liefern („kein Netz in nativen Plugins, bitte Hostfunktion nutzen“).
5. **Windows: LPAC lässt sich nicht über das Token abfragen.** `TokenIsLessPrivilegedAppContainer` liefert auf dem Runner „Parameter falsch“. Der PoC prüft LPAC deshalb über das Verhalten (Datei nur für „ALL APPLICATION PACKAGES“ → verweigert, ohne LPAC → lesbar).
6. **Windows: CPU-Grenze greift mit Verzögerung.** Die Endlosschleife mit 1 s CPU-Grenze endet nach 1,8 s Wanduhr. Die harte CPU-Quote (50 %) und die Prüfintervalle von Windows verlängern das. Die Wanduhr des Agents bleibt die letzte Grenze.
7. **Linux: Starter statt `pre_exec`.** Landlock und seccomp brauchen Speicher und mehrere Systemaufrufe. Im mehrthreadigen Agent ist das nach `fork` riskant. Ein eigener, einthreadiger Starter löst das sauber und kostet etwa 1–3 ms.
8. **Linux: `clone3` muss `ENOSYS` liefern, nicht `EPERM`.** Sonst scheitern auch Threads, weil glibc dann nicht auf `clone` zurückfällt. seccomp kann `clone3` nicht nach Flags filtern (die Argumente liegen im Speicher).
9. **Linux: Landlock wirkt auch gegen für alle lesbare Dateien.** Ohne Landlock könnte ein Plugin als `nobody` alles lesen, was für alle lesbar ist (`/etc`, oft `/home`). Benutzerwechsel allein (Stand PoC G) reicht für native Plugins also nicht.
10. **Ausgabegrenze: weiterlesen statt Pipe schließen.** Schließt der Agent die Pipe beim Erreichen der Grenze, endet das Plugin mit Schreibfehler, bevor der Agent die Überschreitung bemerkt. Der Agent liest deshalb weiter, verwirft den Rest und beendet den Prozess.

## 7. Grenzen und offene Fragen

- **Windows nur auf dem Runner, als Administrator.** Der Agent läuft im Produkt als SYSTEM-Dienst. Nicht getestet: Windows 10/11-Arbeitsplatz, Windows Server 2019/2022, Start aus einem SYSTEM-Dienst, Geräte mit Virenscanner von Drittanbietern.
- **Linux nur mit `nobody`.** Im Produkt braucht jedes Plugin einen eigenen Benutzer (z. B. dynamische UID), sonst könnten sich zwei Plugins gegenseitig Signale schicken (Landlock-Scopes verhindern das ab Kernel 6.12, ältere Kernel nicht).
- **Keine cgroup unter Linux.** rlimits begrenzen je Prozess, nicht je Plugin über mehrere Läufe. Im Produkt: systemd-Scope oder eigene cgroup mit `MemoryMax`, `CPUQuota`, `TasksMax`.
- **seccomp ist eine Verbotsliste.** Ein neuer oder vergessener Systemaufruf ist erlaubt. Eine Erlaubnisliste ist strenger, für beliebige native Plugins aber schwer zu pflegen (siehe ADR-0023).
- **W^X unter Linux unvollständig:** Erst schreiben und später per `mprotect` ausführbar machen wird nicht verhindert.
- **Kein Plugin-SDK**, keine Hostfunktionen über die Pipe, kein Protokoll. Der PoC prüft nur die Sandbox.
- **Ältere Kernel** (ohne Landlock-Netzregeln, < 6.7) und **ältere Windows-Versionen** (ohne LPAC oder Job-Liste) nicht getestet. ADR-0023 schlägt vor, native Plugins dort nicht auszuführen.
- **Nicht untersucht:** Kernel- und Windows-Lücken in den Mechanismen selbst, Seitenkanäle, gemeinsam genutzte Systemressourcen (z. B. Named Objects im Session-Namespace).
- **Nicht ausgeführt (`NOT RUN`):** cargo-audit (cargo-deny prüft dieselbe RustSec-Datenbank), Secret-Scanner, Fuzzing, Release-Build-Messungen, Test als SYSTEM-Dienst.
- Ausgeführt: `cargo fmt --check`, `cargo clippy --all-targets -- -D warnings` (Linux und Windows), alle Tests auf beiden Runnern und im Container, `cargo deny check` 0.22.2 (Lizenzen nur aus der Liste in Abschnitt 3 plus AGPL-3.0-only für das Projekt selbst, Quellen nur crates.io, RustSec-Advisories): **ohne Befund**.
