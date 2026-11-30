# PoC D – Windows-Dienst mit nicht exportierbarem Geräteschlüssel

**Status:** abgeschlossen für den geplanten Umfang: Windows-Runner (ohne TPM) und physischer PC mit TPM 2.0 (siehe Abschnitt 5).
**Bezug:** ADR-0008, R-022, SECURITY_BASELINE.md Abschnitt 4, CLAUDE.md Abschnitt 7.
**Art:** Prototyp. Kein Produktcode.

## 1. Problem

In PoC B lag der private Geräteschlüssel des Agents als Datei im State-Ordner. Für Windows ist beschlossen:
- ein privilegierter Rust-Dienst,
- eine getrennte GUI im Benutzerkontext,
- ein Schlüssel, der das Gerät nicht verlassen kann, möglichst im TPM.

Offen war (R-022), ob sich ein solcher Schlüssel mit der Rust-TLS-Bibliothek (rustls) für mTLS nutzen lässt. Dort ist der Schlüssel normalerweise ein Byte-Array im Prozess. Ebenso offen war, wie Dienst und GUI sicher miteinander sprechen.

## 2. Aufbau

- **Signier-Adapter** (`agent/src/p256.rs`): Eine kleine Schnittstelle `P256Signer` stellt einen Schlüssel dar, der nur signieren kann. Adapter verbinden sie mit:
  - **rustls** (`SigningKey`/`Signer`): für die TLS-1.3-Client-Authentisierung;
  - **rcgen** (`SigningKey`): für den CSR beim Enrollment.

  CNG liefert Signaturen als `r‖s`, TLS und X.509 erwarten DER. Die Umrechnung ist im Adapter.
- **CNG-Schlüssel** (`agent/src/cng.rs`): ECDSA P-256 über `NCryptCreatePersistedKey`, ohne Export-Erlaubnis. Zwei Anbieter:
  - *Microsoft Platform Crypto Provider* (TPM 2.0);
  - *Microsoft Software Key Storage Provider* (nicht exportierbar, aber auf der Platte und per DPAPI geschützt).

  Signiert wird über `NCryptSignHash`; der private Schlüssel ist im Prozess nie sichtbar.
- **Dienst** (`agent/src/main.rs`): läuft als LocalSystem mit Maschinenschlüssel. Er versucht zuerst das TPM und nimmt sonst den Software-Anbieter.
- **Named Pipe** (`agent/src/pipe.rs`), die Schnittstelle zwischen Dienst und GUI:
  - nur lokale Clients;
  - die erste Instanz ist exklusiv, damit kein anderer Prozess den Namen vorher belegen kann;
  - eine explizite, geschützte Zugriffsliste (DACL): SYSTEM und Administratoren haben Vollzugriff, interaktiv angemeldete Benutzer nur Lesen und Schreiben;
  - Anfragen höchstens 4 KiB, nur fest definierte Befehle.

  Der Befehl `status` ist ein Stellvertreter für die spätere Tauri-GUI.
- **Prüfung:**
  - `agent/tests/keys.rs`: CSR und mTLS-Handshake mit dem externen Schlüssel, Negativfall „Zertifikat passt nicht zum Schlüssel“, Export-Versuch, Persistenz;
  - `check-service.ps1`: installiert den Dienst, prüft ihn und entfernt ihn wieder;
  - Workflow `.github/workflows/poc-d-windows.yml`: führt beides auf einem GitHub-Windows-Runner aus.

## 3. Technologien und Abhängigkeiten

| Komponente | Version | Lizenz | Zweck |
| --- | --- | --- | --- |
| windows-sys | 0.61 | MIT / Apache-2.0 | Win32-Aufrufe (CNG, Sicherheit, Pipes) |
| windows-service | 0.8 | MIT / Apache-2.0 | Dienststeuerung |
| tokio | 1.x | MIT | Named Pipe, asynchron |
| rustls, rcgen, ring, serde_json | wie PoC B | Apache-2.0 / ISC / MIT | TLS, CSR, SHA-256, JSON |
| GitHub-Actions-Runner `windows-latest` | – | – | für öffentliche Repositories kostenlos; nur Leserechte, keine Secrets; `actions/checkout` per Commit-Hash fixiert |

Alle Lizenzen sind permissiv und mit AGPL-3.0-only kompatibel. Es gibt keine kostenpflichtigen Dienste. Den CI-Runner braucht nur dieser PoC, das Produkt nicht.

## 4. Ausführen

**Auf dem Windows-Runner:** automatisch bei jeder Änderung an `poc/d-windows` in einem Pull Request, oder manuell unter „Actions → poc-d-windows → Run workflow“.

**Auf einem eigenen Windows-PC ohne Rust (empfohlen für den TPM-Test):**

Der Workflow baut bei jedem Lauf ein fertiges Paket `poc-d-tpm-test` (Dienstprogramm, Schlüsseltests und dieses Skript). Die Programme sind statisch gelinkt und brauchen keine weitere Laufzeit. Sie sind nicht signiert.

1. Prüfen, ob ein TPM vorhanden ist, in PowerShell **als Administrator**: `Get-Tpm`. `TpmPresent` und `TpmReady` sollten `True` sein.
2. Auf GitHub unter „Actions → poc-d-windows“ den neuesten grünen Lauf öffnen. Unten unter „Artifacts“ `poc-d-tpm-test` herunterladen (angemeldet sein). Das Paket bleibt 30 Tage verfügbar.
3. In PowerShell **als Administrator** entpacken und starten (Pfad zur ZIP-Datei anpassen):
   ```powershell
   Expand-Archive "$env:USERPROFILE\Downloads\poc-d-tpm-test.zip" -DestinationPath C:\Temp\poc-d-tpm-test -Force
   cd C:\Temp\poc-d-tpm-test
   Get-ChildItem | Unblock-File
   Set-ExecutionPolicy -Scope Process Bypass
   .\check-service.ps1
   ```
   `Unblock-File` entfernt die Download-Markierung, damit Windows die Programme startet. `Set-ExecutionPolicy -Scope Process` gilt nur für dieses PowerShell-Fenster.

Das Skript führt die Schlüsseltests aus, installiert den Dienst als „DaemonicaPocAgent“, prüft ihn und entfernt Dienst und Schlüssel am Ende wieder. Es bleibt nichts zurück. Den Ordner `C:\Temp\poc-d-tpm-test` danach löschen.

**Auf einem eigenen Windows-PC mit Rust:** Voraussetzungen sind Rust (https://rustup.rs) und die „Build Tools for Visual Studio“ (C++-Workload), wie in PoC B. Dann im Ordner `poc\d-windows` in PowerShell **als Administrator** `.\check-service.ps1` ausführen. Das Skript baut den Dienst selbst.

In der Ausgabe steht unter „Schlüsselanbieter“, ob das TPM verwendet wurde.

## 5. Ergebnisse (2026-11-30)

**Umgebung:**
- GitHub-Runner `windows-latest`: Windows Server 2025 Datacenter (Build 26100), Hyper-V-VM, **ohne TPM**
- Rust 1.100.1
- Lauf: <https://github.com/PanPakaPancake/DaemonicaRMM/actions/runs> (Workflow `poc-d-windows`). Drei grüne Läufe nach den Korrekturen.

| Prüfung | Ergebnis |
| --- | --- |
| CSR mit externem Schlüssel; CA prüft die Signatur | PASS (Software-Referenz, CNG Software-KSP) |
| TLS-1.3-mTLS-Handshake mit CNG-Schlüssel über den rustls-Adapter | PASS |
| Negativ: Zertifikat passt nicht zum Schlüssel → Server lehnt ab | PASS |
| Export des privaten CNG-Schlüssels | **abgelehnt** (`NTE_NOT_SUPPORTED`, 0x80090029) |
| Schlüssel bleibt nach Neuöffnen bzw. Dienst-Neustart gleich | PASS |
| TPM (Microsoft Platform Crypto Provider) | **auf dem Runner nicht vorhanden** (`NTE_DEVICE_NOT_READY`, 0x80090030); Dienst fällt auf Software-KSP zurück |
| Dienst läuft als `SYSTEM`, Client (GUI-Stellvertreter) als normaler Benutzer | PASS |
| Pipe-DACL: geschützt; nur SYSTEM, Administratoren, interaktive Benutzer; kein Zugriff für Jeder, Authentifizierte, Anonym oder Netzwerk | PASS: `D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x12008b;;;IU)` |
| Interaktive Benutzer dürfen keine eigene Pipe-Instanz anlegen | PASS (nach Korrektur, siehe 6.1) |
| Zweiter Prozess kann den Pipe-Namen nicht belegen, solange der Dienst läuft | PASS (`ERROR_ACCESS_DENIED`) |
| Unbekannte Anfrage über die Pipe | abgelehnt |
| `cargo fmt --check`, `cargo clippy --all-targets -D warnings` (Windows) | ohne Befund |

### 5.1 Physischer PC mit TPM (2026-11-30)

**Umgebung:** Timos Windows-PC (Client-Version nicht erfasst), AMD-Firmware-TPM 2.0 (`Get-Tpm`: `TpmPresent`, `TpmReady`, `TpmOwned` = True, Herstellerversion 6.33.0.6). Fertiges Paket `poc-d-tpm-test` aus dem Workflow, ohne Rust auf dem PC. Windows PowerShell 5.1 als Administrator.

| Prüfung | Ergebnis |
| --- | --- |
| Schlüsseltests: CSR und mTLS mit CNG-Schlüssel (Software-KSP und **TPM**) | PASS (3/3, „TPM available“) |
| TPM-Probe: Schlüssel im Platform Crypto Provider anlegen, Export, Signatur | `"tpm":"available"`, Export **abgelehnt**, Signatur ok |
| Dienst (SYSTEM) legt seinen Geräteschlüssel im **TPM** an | PASS, Anbieter „Microsoft Platform Crypto Provider (TPM)“ |
| Export des privaten TPM-Schlüssels durch den Dienst | **abgelehnt** (`NTE_BAD_TYPE`, 0x8009000A) |
| Dienst signiert mit dem TPM-Schlüssel | PASS |
| TPM-Schlüssel bleibt nach Dienst-Neustart gleich | PASS |
| Pipe-DACL, Pipe-Instanz, Name-Belegung, unbekannte Anfrage, Client nicht SYSTEM | PASS (wie auf dem Runner) |
| Aufräumen: Dienst entfernt, TPM-Schlüssel gelöscht | PASS |

Alle Prüfungen bestanden. Damit ist R-022 auch mit echtem TPM belegt: rustls und rcgen arbeiten über den Adapter mit einem Schlüssel, der das TPM nicht verlassen kann.

Hinweis: Windows PowerShell 5.1 las das Skript zunächst als ANSI und zeigte Umlaute falsch an. Das Skript ist jetzt als UTF-8 mit BOM gespeichert.

Zusätzlich lief der plattformunabhängige Teil auf Linux: DER-Umrechnung, CSR und mTLS mit dem Referenzschlüssel.

## 6. Befunde

1. **Pipe-Rechte (im PoC behoben):** Der erste Entwurf gab interaktiven Benutzern `GRGW`, also Lesen und Schreiben. Bei Named Pipes enthält „Schreiben“ das Recht `FILE_CREATE_PIPE_INSTANCE`. Ein normaler Benutzer hätte damit eine eigene Server-Instanz anlegen können. Die GUI eines anderen Benutzers hätte sich dann womöglich mit ihr verbunden statt mit dem Dienst.

   Der Runner-Lauf zeigte die Maske `0x12019f`, die dieses Bit enthält. Jetzt bekommen interaktive Benutzer nur noch `0x12008b`, also Lesen und Daten schreiben. Das Prüfskript kontrolliert das Bit ausdrücklich; mit der alten DACL schlägt die Prüfung fehl.
2. **R-022 technisch gelöst, für den Software-Anbieter:**
   - rustls und rcgen arbeiten über einen schmalen Adapter mit einem Schlüssel, der nur signieren kann;
   - es braucht keinen zusätzlichen Crate und keine Kopie des Schlüssels im Prozess;
   - derselbe Adapter funktioniert mit jedem Anbieter, der ECDSA P-256 signiert.

   Mit echtem TPM (AMD-fTPM) am 2026-11-30 ebenfalls nachgewiesen, siehe 5.1.
3. **Richtlinie bei fehlendem TPM ist offen.** Der Dienst nimmt ohne TPM den Software-Anbieter. Der Schlüssel ist dann nicht exportierbar, aber mit Administratorrechten und Offline-Zugriff auf die Platte angreifbarer als im TPM. Möglich sind:
   - TPM Pflicht;
   - Software-Anbieter erlaubt und im Portal sichtbar gekennzeichnet;
   - Entscheidung pro Mandant.

   **Entschieden von Timo am 2026-11-30** (R-027): Ohne TPM ist der Software-Anbieter erlaubt. Solche Geräte werden im Portal sichtbar als „ohne TPM“ markiert, und ein Mandant kann TPM verpflichtend machen. Umsetzung in Phase 1.
4. **Die GUI muss den Dienst erkennen.** Die DACL verhindert fremde Instanzen bei normalen Benutzern. Ein Administrator oder ein Prozess mit SYSTEM-Rechten könnte sich trotzdem als Dienst ausgeben. Die GUI sollte vor jeder Anfrage prüfen, dass der Server-Prozess der Pipe der installierte Dienst ist (`GetNamedPipeServerProcessId` und Dienstabfrage). Das ist nicht umgesetzt (neu R-026).

## 7. Grenzen und offene Fragen

- **TPM nur auf einem PC getestet** (AMD-fTPM). Intel PTT und diskrete TPM-Chips sind nicht geprüft. Bei TPM-Schlüsseln offen sind die Signaturdauer (TPMs sind langsam, wichtig für häufige TLS-Handshakes), das Verhalten nach BIOS- oder TPM-Reset und die Attestierung beim Enrollment.
- **Nur ein Benutzer auf dem Runner.** Dass ein *nicht privilegierter* Benutzer keine Pipe-Instanz anlegen kann, ist über die DACL-Maske geprüft, nicht mit einem echten zweiten Benutzerkonto.
- **Keine echte GUI:** Tauri 2 und die Anmeldung der GUI beim Dienst sind nicht Teil dieses PoC. Der Befehl `status` ist nur ein Stellvertreter.
- **Kein Anschluss an das Gateway aus PoC B:** Der Adapter ist mit einem rustls-Server im Speicher geprüft. Der Einbau in den tonic-/tokio-tungstenite-Client des Agents ist ein kleiner nächster Schritt.
- Nicht untersucht: Dienst-Härtung (eigenes Dienstkonto statt LocalSystem, Dienst-SID, eingeschränkte Token), Code-Signatur (SignPath), Update des Dienstes, Ereignisprotokoll.
- **Nicht ausgeführt (`NOT RUN`):** cargo-audit, Secret-Scanner, Messung der TPM-Signaturdauer, Test mit Intel-PTT oder diskretem TPM.

## 8. Wie der echte TPM-Test aussieht

Auf einem PC mit TPM 2.0 zeigt `check-service.ps1`:
- bei der TPM-Probe `"tpm":"available"`, `"private_export":"refused"`, `"sign_ok":true`;
- unter „Schlüsselanbieter“ den Eintrag „Microsoft Platform Crypto Provider (TPM)“.

Dann ist R-022 auch für das TPM belegt. Alle Prüfungen müssen „PASS“ zeigen. Ergebnis vom 2026-11-30: siehe 5.1.
