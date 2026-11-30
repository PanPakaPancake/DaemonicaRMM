//! PoC H: Prozess-Sandbox für native Plugins.
//!
//! Ein natives Plugin ist ein fertig kompiliertes Programm. Es hat keine WASM-Sandbox,
//! deshalb ist die Prozess-Sandbox des Betriebssystems die einzige Schutzschicht.
//! Dieser Prototyp startet ein Plugin als eigenen Prozess mit allen Schutzschichten,
//! die das Betriebssystem ohne Zusatzsoftware bietet:
//!
//! - **Windows:** Less Privileged AppContainer (LPAC) ohne Capabilities, Job Object
//!   (Speicher, CPU-Zeit, CPU-Anteil, genau ein Prozess, UI-Sperren, Kill beim
//!   Schließen), Prozess-Mitigations (kein dynamischer Code, kein Win32k, keine
//!   Kindprozesse, keine Bilder von Netzlaufwerken oder mit niedriger Integrität),
//!   nur die drei Pipe-Handles werden vererbt, minimale Umgebung.
//! - **Linux:** eigener Starter (`sandbox-launcher`), der vor dem `execve` des Plugins
//!   Namespaces (Netz, IPC, UTS), rlimits, Benutzerwechsel, `NO_NEW_PRIVS`, Landlock
//!   (Dateisystem, TCP, Signale) und einen seccomp-Filter setzt.
//!
//! Gemeinsam für beide: Zeitlimit (Wanduhr), Ausgabegrenze, leere Umgebung.
//!
//! Prototyp, kein Produktcode.

use std::io::{Read, Write};
use std::path::PathBuf;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::thread::JoinHandle;
use std::time::Duration;

#[cfg(target_os = "linux")]
pub mod linux;
#[cfg(windows)]
pub mod windows;

/// Grenzen für einen Plugin-Lauf.
#[derive(Clone, Debug)]
pub struct Limits {
    /// Speicherobergrenze in Byte (Linux: Adressraum, Windows: zugesicherter Speicher).
    pub memory_bytes: u64,
    /// CPU-Zeit in Sekunden (Benutzerzeit).
    pub cpu_seconds: u64,
    /// Wanduhr: danach wird der Prozess beendet.
    pub wall_timeout: Duration,
    /// Höchstmenge an Ausgabe (stdout und stderr jeweils).
    pub max_output: usize,
    /// Windows: CPU-Anteil in Prozent (harte Obergrenze für den ganzen Job).
    pub cpu_rate_percent: u32,
}

impl Default for Limits {
    fn default() -> Self {
        Self {
            memory_bytes: 128 * 1024 * 1024,
            cpu_seconds: 2,
            wall_timeout: Duration::from_secs(10),
            max_output: 1024 * 1024,
            cpu_rate_percent: 50,
        }
    }
}

/// Einzelne Schutzschichten. Nur für Mutationstests abschaltbar: Ein Test schaltet
/// eine Schicht ab und prüft, dass der Angriff dann durchkommt (der Test ist also
/// empfindlich) oder dass eine andere Schicht ihn trotzdem aufhält.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Layer {
    // Linux
    Namespaces,
    Rlimits,
    DropUser,
    Landlock,
    Seccomp,
    // Windows
    AppContainer,
    Lpac,
    JobObject,
    Mitigations,
    ChildProcessPolicy,
}

impl Layer {
    pub fn name(self) -> &'static str {
        match self {
            Layer::Namespaces => "namespaces",
            Layer::Rlimits => "rlimits",
            Layer::DropUser => "dropuser",
            Layer::Landlock => "landlock",
            Layer::Seccomp => "seccomp",
            Layer::AppContainer => "appcontainer",
            Layer::Lpac => "lpac",
            Layer::JobObject => "jobobject",
            Layer::Mitigations => "mitigations",
            Layer::ChildProcessPolicy => "childprocess",
        }
    }

    pub fn parse(s: &str) -> Option<Layer> {
        ALL_LAYERS.iter().copied().find(|l| l.name() == s)
    }
}

pub const ALL_LAYERS: [Layer; 10] = [
    Layer::Namespaces,
    Layer::Rlimits,
    Layer::DropUser,
    Layer::Landlock,
    Layer::Seccomp,
    Layer::AppContainer,
    Layer::Lpac,
    Layer::JobObject,
    Layer::Mitigations,
    Layer::ChildProcessPolicy,
];

/// Konfiguration eines Laufs.
#[derive(Clone, Debug)]
pub struct SandboxConfig {
    /// Verzeichnis des Plugins. Nur dieses Verzeichnis ist für das Plugin lesbar
    /// (neben den Systembibliotheken), und auch nur lesend.
    pub plugin_dir: PathBuf,
    /// Programmdatei des Plugins (muss in `plugin_dir` liegen).
    pub plugin_exe: PathBuf,
    pub args: Vec<String>,
    pub limits: Limits,
    /// Linux: Pfad zum `sandbox-launcher`.
    pub launcher: PathBuf,
    /// Linux: Benutzer und Gruppe, unter denen das Plugin läuft.
    pub uid: u32,
    pub gid: u32,
    /// Windows: Name des AppContainer-Profils (eins je Plugin).
    pub container_name: String,
    /// Nur für Mutationstests.
    pub disabled: Vec<Layer>,
}

impl SandboxConfig {
    pub fn is_on(&self, layer: Layer) -> bool {
        !self.disabled.contains(&layer)
    }
}

/// Warum der Agent den Prozess beendet hat.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum KillReason {
    WallTimeout,
    OutputLimit,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Exit {
    /// Normales Ende mit Exit-Code (Windows: auch NTSTATUS-Codes wie 0xC0000409).
    Code(i64),
    /// Linux: durch Signal beendet (z. B. SIGXCPU, SIGKILL durch rlimit).
    Signal(i32),
    /// Vom Agent beendet.
    Killed(KillReason),
}

#[derive(Debug)]
pub struct RunOutput {
    pub exit: Exit,
    pub stdout: Vec<u8>,
    pub stderr: Vec<u8>,
    pub elapsed: Duration,
    /// Windows: höchster zugesicherter Speicher des Prozesses laut Job Object.
    pub peak_memory: Option<u64>,
}

impl RunOutput {
    pub fn stdout_str(&self) -> String {
        String::from_utf8_lossy(&self.stdout).into_owned()
    }
    pub fn stderr_str(&self) -> String {
        String::from_utf8_lossy(&self.stderr).into_owned()
    }
    /// Sucht die Zeile `RESULT <name> <allowed|denied> ...` und liefert `allowed`/`denied`.
    pub fn result(&self, name: &str) -> Option<String> {
        let out = self.stdout_str();
        out.lines().find_map(|l| {
            let mut it = l.split_whitespace();
            if it.next() == Some("RESULT") && it.next() == Some(name) {
                it.next().map(str::to_string)
            } else {
                None
            }
        })
    }
    /// Sucht `INFO key=value`.
    pub fn info(&self, key: &str) -> Option<String> {
        let out = self.stdout_str();
        let prefix = format!("INFO {key}=");
        out.lines()
            .find_map(|l| l.strip_prefix(&prefix).map(|v| v.trim().to_string()))
    }
}

/// Startet das Plugin in der Sandbox, übergibt `input` auf stdin und wartet auf das Ende.
pub fn run(cfg: &SandboxConfig, input: &[u8]) -> std::io::Result<RunOutput> {
    #[cfg(target_os = "linux")]
    {
        linux::run(cfg, input)
    }
    #[cfg(windows)]
    {
        windows::run(cfg, input)
    }
    #[cfg(not(any(target_os = "linux", windows)))]
    {
        let _ = (cfg, input);
        Err(std::io::Error::other("nur Linux und Windows"))
    }
}

// ---------------------------------------------------------------------------
// Hilfen für beide Plattformen: Ausgabe begrenzt lesen, Eingabe schreiben.

pub(crate) struct Capture {
    pub handle: JoinHandle<Vec<u8>>,
}

/// Liest höchstens `limit` Byte. Bei mehr wird `overflow` gesetzt und das Lesen beendet;
/// der Agent beendet daraufhin den Prozess.
pub(crate) fn capture<R: Read + Send + 'static>(
    mut r: R,
    limit: usize,
    overflow: Arc<AtomicBool>,
) -> Capture {
    let handle = std::thread::spawn(move || {
        let mut buf = Vec::new();
        let mut chunk = [0u8; 16 * 1024];
        loop {
            match r.read(&mut chunk) {
                Ok(0) | Err(_) => break,
                Ok(n) => {
                    if buf.len() + n > limit {
                        // Grenze erreicht: Rest verwerfen, aber weiterlesen, bis der Agent
                        // den Prozess beendet (sonst endet das Plugin mit Schreibfehler,
                        // bevor die Überschreitung bemerkt wird).
                        let rest = limit.saturating_sub(buf.len());
                        buf.extend_from_slice(&chunk[..rest.min(n)]);
                        overflow.store(true, Ordering::SeqCst);
                        continue;
                    }
                    buf.extend_from_slice(&chunk[..n]);
                }
            }
        }
        buf
    });
    Capture { handle }
}

pub(crate) fn feed<W: Write + Send + 'static>(mut w: W, input: Vec<u8>) {
    std::thread::spawn(move || {
        let _ = w.write_all(&input);
        // Drop schließt die Pipe; das Plugin sieht EOF.
    });
}
