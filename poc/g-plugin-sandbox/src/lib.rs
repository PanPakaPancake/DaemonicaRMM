//! PoC G: WASM-Plugin-Sandbox. Prototyp, kein Produktcode.
//!
//! Ablauf im Agent (oder Server/Collector):
//! 1. `verify`: Herausgebersignatur, lokale Freigabe, Widerruf, Manifest,
//!    Ausführungsziel und Capabilities prüfen (default-deny).
//! 2. `run_isolated`: Plugin in einem eigenen, eingeschränkten Prozess
//!    (`plugin-host`) ausführen. Der privilegierte Prozess lädt nie Plugin-Code.
//! 3. Im Kindprozess `run_in_sandbox`: wasmtime mit Rechenzeit- (Fuel),
//!    Wanduhr- (Epoch), Speicher-, Stack- und Ausgabegrenzen. Kein WASI.
//!    Nur die Host-Funktionen der freigegebenen Capabilities sind gelinkt.

use ed25519_dalek::{Signature, Verifier, VerifyingKey};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, BTreeSet};
use std::fmt;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};
use wasmtime::{
    Caller, Config, Engine, Linker, Module, Store, StoreLimits, StoreLimitsBuilder, Trap,
};

/// Maximale Paketgrößen (vor jedem Parsen geprüft).
pub const MAX_WASM_BYTES: usize = 4 * 1024 * 1024;
pub const MAX_MANIFEST_BYTES: usize = 16 * 1024;
/// Domänentrennung für die Signatur.
const SIGN_CONTEXT: &[u8] = b"daemonica-plugin-v1\0";

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Target {
    Endpoint,
    Server,
    NetworkCollector,
}

/// Grenzen, die ein Plugin anfordern darf; die Host-Richtlinie deckelt sie.
#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq, Eq)]
pub struct Limits {
    pub fuel: u64,
    pub memory_bytes: usize,
    pub wall_ms: u64,
    pub output_bytes: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct Manifest {
    pub name: String,
    pub version: String,
    pub target: Target,
    pub capabilities: BTreeSet<String>,
    pub limits: Limits,
}

/// Was ein Ziel höchstens erlaubt. Kommt aus der Installation, nicht vom Plugin.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct HostPolicy {
    pub target: Target,
    pub allowed_capabilities: BTreeSet<String>,
    pub max: Limits,
}

impl HostPolicy {
    pub fn endpoint() -> Self {
        HostPolicy {
            target: Target::Endpoint,
            allowed_capabilities: ["log", "metrics", "device.hostname"]
                .into_iter()
                .map(String::from)
                .collect(),
            max: Limits {
                fuel: 500_000_000,
                memory_bytes: 16 * 1024 * 1024,
                wall_ms: 2_000,
                output_bytes: 64 * 1024,
            },
        }
    }
}

/// Ein Plugin-Paket, wie es aus dem lokalen Repository kommt.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Package {
    pub manifest: String,
    pub wasm: Vec<u8>,
    pub publisher: String,
    pub signature: Vec<u8>,
}

/// Digest über Manifest und Code: Grundlage für Signatur, Freigabe und Widerruf.
pub fn package_digest(manifest: &str, wasm: &[u8]) -> [u8; 32] {
    let mut h = Sha256::new();
    h.update(SIGN_CONTEXT);
    h.update(Sha256::digest(manifest.as_bytes()));
    h.update(Sha256::digest(wasm));
    h.finalize().into()
}

/// Lokales Vertrauen der Installation.
#[derive(Default)]
pub struct TrustStore {
    pub publishers: BTreeMap<String, VerifyingKey>,
    pub revoked_publishers: BTreeSet<String>,
    /// lokal freigegebene Paket-Digests (hex)
    pub approved: BTreeSet<String>,
    /// gesperrte Paket-Digests (hex), wirken auch auf freigegebene
    pub revoked: BTreeSet<String>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum SandboxError {
    /// Paket oder Plugin wird gar nicht erst ausgeführt.
    Rejected(String),
    /// Eine Grenze wurde erreicht (Fuel, Zeit, Speicher, Stack, Ausgabe).
    Limit(String),
    /// Plugin ist abgestürzt (Trap) oder hat einen Fehlercode geliefert.
    Failed(String),
    /// Der isolierte Prozess ist ausgefallen oder lieferte Unsinn.
    Host(String),
}

impl fmt::Display for SandboxError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{self:?}")
    }
}

impl std::error::Error for SandboxError {}

#[derive(Debug, Clone)]
pub struct VerifiedPlugin {
    pub manifest: Manifest,
    pub wasm: Vec<u8>,
    pub digest: String,
}

/// Prüft Signatur, Freigabe, Widerruf, Manifest und Ziel. Default-deny.
pub fn verify(
    pkg: &Package,
    trust: &TrustStore,
    policy: &HostPolicy,
) -> Result<VerifiedPlugin, SandboxError> {
    use SandboxError::Rejected;
    if pkg.wasm.len() > MAX_WASM_BYTES || pkg.manifest.len() > MAX_MANIFEST_BYTES {
        return Err(Rejected("package too large".into()));
    }
    if trust.revoked_publishers.contains(&pkg.publisher) {
        return Err(Rejected("publisher revoked".into()));
    }
    let key = trust
        .publishers
        .get(&pkg.publisher)
        .ok_or_else(|| Rejected("unknown publisher".into()))?;
    let sig = Signature::from_slice(&pkg.signature)
        .map_err(|_| Rejected("malformed signature".into()))?;
    let digest = package_digest(&pkg.manifest, &pkg.wasm);
    key.verify(&digest, &sig)
        .map_err(|_| Rejected("bad signature".into()))?;
    let digest_hex = hex::encode(digest);
    if trust.revoked.contains(&digest_hex) {
        return Err(Rejected("package revoked".into()));
    }
    if !trust.approved.contains(&digest_hex) {
        return Err(Rejected("package not approved locally".into()));
    }
    let manifest: Manifest =
        serde_json::from_str(&pkg.manifest).map_err(|e| Rejected(format!("bad manifest: {e}")))?;
    if manifest.target != policy.target {
        return Err(Rejected(format!(
            "plugin target {:?} does not match host target {:?}",
            manifest.target, policy.target
        )));
    }
    for c in &manifest.capabilities {
        if !policy.allowed_capabilities.contains(c) {
            return Err(Rejected(format!("capability not allowed here: {c}")));
        }
    }
    let l = manifest.limits;
    let m = policy.max;
    if l.fuel > m.fuel
        || l.memory_bytes > m.memory_bytes
        || l.wall_ms > m.wall_ms
        || l.output_bytes > m.output_bytes
    {
        return Err(Rejected("requested limits exceed host policy".into()));
    }
    Ok(VerifiedPlugin {
        manifest,
        wasm: pkg.wasm.clone(),
        digest: digest_hex,
    })
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct Output {
    pub exit_code: i32,
    pub logs: Vec<String>,
    pub metrics: Vec<(String, f64)>,
    pub fuel_used: u64,
    pub elapsed_ms: u64,
    /// Benutzer-ID des ausführenden Prozesses (nur zur Prüfung im PoC).
    pub uid: Option<u32>,
}

struct HostState {
    limits: StoreLimits,
    out: Output,
    out_bytes: usize,
    max_out: usize,
    hostname: String,
}

fn charge(caller: &mut Caller<'_, HostState>, n: usize) -> wasmtime::Result<()> {
    let s = caller.data_mut();
    s.out_bytes = s.out_bytes.saturating_add(n);
    if s.out_bytes > s.max_out {
        return Err(wasmtime::Error::msg("output limit exceeded"));
    }
    Ok(())
}

/// Liest `len` Bytes ab `ptr` aus dem Plugin-Speicher, mit Bereichsprüfung.
fn read_mem(caller: &mut Caller<'_, HostState>, ptr: i32, len: i32) -> wasmtime::Result<Vec<u8>> {
    let mem = caller
        .get_export("memory")
        .and_then(|e| e.into_memory())
        .ok_or_else(|| wasmtime::Error::msg("plugin exports no memory"))?;
    let (ptr, len) = (ptr as u32 as usize, len as u32 as usize);
    let data = mem.data(&caller);
    let end = ptr
        .checked_add(len)
        .filter(|e| *e <= data.len())
        .ok_or_else(|| wasmtime::Error::msg("pointer out of bounds"))?;
    Ok(data[ptr..end].to_vec())
}

fn engine() -> Result<Engine, SandboxError> {
    let mut c = Config::new();
    c.consume_fuel(true)
        .epoch_interruption(true)
        .max_wasm_stack(256 * 1024)
        // kleine Reservierung, damit Prozess-Speicherlimits (RLIMIT_AS) greifen können
        .memory_reservation(64 * 1024 * 1024)
        .memory_guard_size(64 * 1024)
        .memory_reservation_for_growth(0);
    Engine::new(&c).map_err(|e| SandboxError::Host(format!("engine: {e}")))
}

/// Führt ein bereits geprüftes Plugin in diesem Prozess aus (im Produkt nur
/// im isolierten Kindprozess aufrufen). `run` ist der einzige Einstiegspunkt.
pub fn run_in_sandbox(manifest: &Manifest, wasm: &[u8]) -> Result<Output, SandboxError> {
    let engine = engine()?;
    let module = Module::new(&engine, wasm)
        .map_err(|e| SandboxError::Rejected(format!("invalid module: {e}")))?;

    // Default-deny: jede Importfunktion muss zu einer freigegebenen Capability gehören.
    let caps = &manifest.capabilities;
    for imp in module.imports() {
        let needed = match (imp.module(), imp.name()) {
            ("daemonica", "log") => "log",
            ("daemonica", "emit_metric") => "metrics",
            ("daemonica", "hostname") => "device.hostname",
            (m, n) => {
                return Err(SandboxError::Rejected(format!(
                    "import not allowed: {m}::{n}"
                )));
            }
        };
        if !caps.contains(needed) {
            return Err(SandboxError::Rejected(format!(
                "import {}::{} needs capability {needed}",
                imp.module(),
                imp.name()
            )));
        }
    }

    let mut linker: Linker<HostState> = Linker::new(&engine);
    let wrap = |e: wasmtime::Error| SandboxError::Host(e.to_string());
    if caps.contains("log") {
        linker
            .func_wrap(
                "daemonica",
                "log",
                |mut c: Caller<'_, HostState>, ptr: i32, len: i32| -> wasmtime::Result<()> {
                    charge(&mut c, len.max(0) as usize)?;
                    let b = read_mem(&mut c, ptr, len)?;
                    c.data_mut()
                        .out
                        .logs
                        .push(String::from_utf8_lossy(&b).into_owned());
                    Ok(())
                },
            )
            .map_err(wrap)?;
    }
    if caps.contains("metrics") {
        linker
            .func_wrap(
                "daemonica",
                "emit_metric",
                |mut c: Caller<'_, HostState>,
                 ptr: i32,
                 len: i32,
                 v: f64|
                 -> wasmtime::Result<()> {
                    if len > 128 {
                        return Err(wasmtime::Error::msg("metric name too long"));
                    }
                    charge(&mut c, len.max(0) as usize + 8)?;
                    let b = read_mem(&mut c, ptr, len)?;
                    let name = String::from_utf8(b)
                        .map_err(|_| wasmtime::Error::msg("metric name not utf-8"))?;
                    c.data_mut().out.metrics.push((name, v));
                    Ok(())
                },
            )
            .map_err(wrap)?;
    }
    if caps.contains("device.hostname") {
        linker
            .func_wrap(
                "daemonica",
                "hostname",
                |mut c: Caller<'_, HostState>, ptr: i32, cap: i32| -> wasmtime::Result<i32> {
                    let name = c.data().hostname.clone().into_bytes();
                    if (cap as u32 as usize) < name.len() {
                        return Ok(-1);
                    }
                    let mem = c
                        .get_export("memory")
                        .and_then(|e| e.into_memory())
                        .ok_or_else(|| wasmtime::Error::msg("plugin exports no memory"))?;
                    mem.write(&mut c, ptr as u32 as usize, &name)
                        .map_err(|_| wasmtime::Error::msg("pointer out of bounds"))?;
                    Ok(name.len() as i32)
                },
            )
            .map_err(wrap)?;
    }

    let l = manifest.limits;
    let state = HostState {
        limits: StoreLimitsBuilder::new()
            .memory_size(l.memory_bytes)
            .memories(1)
            .tables(1)
            .table_elements(10_000)
            .instances(1)
            .trap_on_grow_failure(true)
            .build(),
        out: Output::default(),
        out_bytes: 0,
        max_out: l.output_bytes,
        hostname: hostname(),
    };
    let mut store = Store::new(&engine, state);
    store.limiter(|s| &mut s.limits);
    store.set_fuel(l.fuel).map_err(wrap)?;
    // Wanduhr: Epoch alle 10 ms, Abbruch nach wall_ms.
    store.set_epoch_deadline(l.wall_ms.div_ceil(10).max(1));
    store.epoch_deadline_trap();

    let stop = Arc::new(AtomicBool::new(false));
    let ticker = {
        let (engine, stop) = (engine.clone(), stop.clone());
        std::thread::spawn(move || {
            while !stop.load(Ordering::Relaxed) {
                std::thread::sleep(Duration::from_millis(10));
                engine.increment_epoch();
            }
        })
    };
    let start = Instant::now();
    let result = (|| {
        let instance = linker
            .instantiate(&mut store, &module)
            .map_err(|e| classify(e, "instantiate"))?;
        let run = instance
            .get_typed_func::<(), i32>(&mut store, "run")
            .map_err(|e| SandboxError::Rejected(format!("no run export: {e}")))?;
        run.call(&mut store, ()).map_err(|e| classify(e, "run"))
    })();
    stop.store(true, Ordering::Relaxed);
    let _ = ticker.join();

    let code = result?;
    let fuel_left = store.get_fuel().unwrap_or(0);
    let mut out = std::mem::take(&mut store.data_mut().out);
    out.exit_code = code;
    out.fuel_used = l.fuel - fuel_left;
    out.elapsed_ms = start.elapsed().as_millis() as u64;
    out.uid = current_uid();
    if code != 0 {
        return Err(SandboxError::Failed(format!("plugin returned {code}")));
    }
    Ok(out)
}

fn classify(e: wasmtime::Error, stage: &str) -> SandboxError {
    let msg = format!("{stage}: {e:#}");
    if let Some(t) = e.downcast_ref::<Trap>() {
        return match t {
            Trap::OutOfFuel => SandboxError::Limit("fuel exhausted".into()),
            Trap::Interrupt => SandboxError::Limit("wall-clock limit".into()),
            Trap::StackOverflow => SandboxError::Limit("stack overflow".into()),
            _ => SandboxError::Failed(msg),
        };
    }
    let lower = msg.to_lowercase();
    if lower.contains("output limit") {
        SandboxError::Limit("output limit".into())
    } else if lower.contains("memory") && (lower.contains("limit") || lower.contains("grow")) {
        SandboxError::Limit(format!("memory: {msg}"))
    } else {
        SandboxError::Failed(msg)
    }
}

fn hostname() -> String {
    std::fs::read_to_string("/proc/sys/kernel/hostname")
        .map(|s| s.trim().to_string())
        .or_else(|_| std::env::var("COMPUTERNAME"))
        .unwrap_or_else(|_| "unknown".into())
}

fn current_uid() -> Option<u32> {
    #[cfg(unix)]
    {
        Some(unsafe { libc::geteuid() })
    }
    #[cfg(not(unix))]
    {
        None
    }
}

/// Auftrag an den Kindprozess `plugin-host` (über stdin, JSON).
#[derive(Serialize, Deserialize)]
pub struct HostRequest {
    pub manifest: Manifest,
    pub wasm_hex: String,
}

/// Ergebnis vom Kindprozess (über stdout, JSON).
#[derive(Serialize, Deserialize)]
pub enum HostResponse {
    Ok(Output),
    Err(String, String),
}

/// Einschränkungen für den Kindprozess.
#[derive(Debug, Clone, Copy)]
pub struct Isolation {
    /// harte Obergrenze über alles (Kompilieren + Ausführen)
    pub timeout: Duration,
    /// Adressraum des Kindprozesses (Linux, RLIMIT_AS)
    pub address_space_bytes: u64,
    /// CPU-Sekunden des Kindprozesses (Linux, RLIMIT_CPU)
    pub cpu_seconds: u64,
}

impl Default for Isolation {
    fn default() -> Self {
        Isolation {
            timeout: Duration::from_secs(10),
            address_space_bytes: 1024 * 1024 * 1024,
            cpu_seconds: 10,
        }
    }
}

/// Führt ein geprüftes Plugin im Kindprozess `host_exe` aus. Ein Absturz oder
/// Hänger dort betrifft den aufrufenden (privilegierten) Prozess nicht.
pub fn run_isolated(
    plugin: &VerifiedPlugin,
    host_exe: &std::path::Path,
    iso: Isolation,
) -> Result<Output, SandboxError> {
    use std::io::{Read, Write};
    use std::process::{Command, Stdio};
    let req = serde_json::to_vec(&HostRequest {
        manifest: plugin.manifest.clone(),
        wasm_hex: hex::encode(&plugin.wasm),
    })
    .map_err(|e| SandboxError::Host(e.to_string()))?;

    let mut cmd = Command::new(host_exe);
    cmd.env_clear()
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        let (as_bytes, cpu) = (iso.address_space_bytes, iso.cpu_seconds);
        // Läuft im Kind zwischen fork und exec: nur async-signal-sichere Aufrufe.
        unsafe {
            cmd.pre_exec(move || {
                let lim = |r, v: u64| {
                    let l = libc::rlimit {
                        rlim_cur: v,
                        rlim_max: v,
                    };
                    if libc::setrlimit(r, &l) != 0 {
                        return Err(std::io::Error::last_os_error());
                    }
                    Ok(())
                };
                lim(libc::RLIMIT_AS, as_bytes)?;
                lim(libc::RLIMIT_CPU, cpu)?;
                lim(libc::RLIMIT_NOFILE, 32)?;
                lim(libc::RLIMIT_CORE, 0)?;
                if libc::prctl(libc::PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != 0 {
                    return Err(std::io::Error::last_os_error());
                }
                // Läuft der Aufrufer als root, auf "nobody" wechseln (65534).
                if libc::geteuid() == 0
                    && (libc::setgroups(0, std::ptr::null()) != 0
                        || libc::setgid(65534) != 0
                        || libc::setuid(65534) != 0)
                {
                    return Err(std::io::Error::last_os_error());
                }
                Ok(())
            });
        }
    }
    let mut child = cmd
        .spawn()
        .map_err(|e| SandboxError::Host(format!("spawn: {e}")))?;
    let mut stdin = child.stdin.take().expect("stdin");
    let writer = std::thread::spawn(move || {
        let _ = stdin.write_all(&req);
    });
    let mut stdout = child.stdout.take().expect("stdout");
    let reader = std::thread::spawn(move || {
        let mut buf = Vec::new();
        // höchstens 1 MiB Antwort lesen
        let _ = (&mut stdout).take(1024 * 1024).read_to_end(&mut buf);
        buf
    });
    let deadline = Instant::now() + iso.timeout;
    let status = loop {
        match child.try_wait() {
            Ok(Some(s)) => break s,
            Ok(None) if Instant::now() >= deadline => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(SandboxError::Limit("host process timeout".into()));
            }
            Ok(None) => std::thread::sleep(Duration::from_millis(5)),
            Err(e) => return Err(SandboxError::Host(format!("wait: {e}"))),
        }
    };
    let _ = writer.join();
    let buf = reader.join().unwrap_or_default();
    let resp: HostResponse = serde_json::from_slice(&buf).map_err(|_| {
        SandboxError::Host(format!("host process failed ({status}), no valid answer"))
    })?;
    match resp {
        HostResponse::Ok(o) => Ok(o),
        HostResponse::Err(kind, msg) => Err(match kind.as_str() {
            "Rejected" => SandboxError::Rejected(msg),
            "Limit" => SandboxError::Limit(msg),
            "Failed" => SandboxError::Failed(msg),
            _ => SandboxError::Host(msg),
        }),
    }
}
