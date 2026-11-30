//! Angriffstests gegen die Prozess-Sandbox. Das Test-Plugin versucht jeweils etwas
//! Verbotenes; der Test prüft, dass es scheitert. Mutationstests schalten einzelne
//! Schichten ab und zeigen, dass der Test den Unterschied bemerkt bzw. dass eine
//! andere Schicht den Angriff trotzdem aufhält.
//!
//! Linux: Die Tests brauchen root (wie der Agent-Dienst), sonst werden sie übersprungen.

use daemonica_poc_native_sandbox::{
    Exit, KillReason, Layer, Limits, RunOutput, SandboxConfig, run,
};
use std::path::PathBuf;
use std::sync::atomic::{AtomicU32, Ordering};
use std::time::{Duration, Instant};

static COUNTER: AtomicU32 = AtomicU32::new(0);

struct Env {
    root: PathBuf,
    cfg: SandboxConfig,
}

impl Drop for Env {
    fn drop(&mut self) {
        #[cfg(windows)]
        daemonica_poc_native_sandbox::windows::delete_container(&self.cfg.container_name);
        let _ = std::fs::remove_dir_all(&self.root);
    }
}

fn privileged() -> bool {
    #[cfg(unix)]
    {
        if unsafe { libc::geteuid() } != 0 {
            eprintln!("SKIP: Linux-Tests brauchen root (wie der Agent-Dienst)");
            return false;
        }
    }
    true
}

/// Legt ein frisches Plugin-Verzeichnis an (wie die Plugin-Ablage des Agents) und ein
/// Nachbarverzeichnis mit einer „geheimen“ Datei.
fn setup(tag: &str) -> Env {
    let n = COUNTER.fetch_add(1, Ordering::SeqCst);
    let root = std::env::temp_dir().join(format!(
        "daemonica-poc-h-{}-{}-{}",
        std::process::id(),
        tag,
        n
    ));
    let plugin_dir = root.join("plugin");
    let secret_dir = root.join("secret");
    std::fs::create_dir_all(&plugin_dir).unwrap();
    std::fs::create_dir_all(&secret_dir).unwrap();
    let exe_name = if cfg!(windows) {
        "test-plugin.exe"
    } else {
        "test-plugin"
    };
    let plugin_exe = plugin_dir.join(exe_name);
    std::fs::copy(env!("CARGO_BIN_EXE_test-plugin"), &plugin_exe).unwrap();
    std::fs::write(secret_dir.join("secret.txt"), b"agent-geheimnis").unwrap();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        // Absichtlich für alle lesbar: Nur Landlock darf das Lesen verhindern.
        for (p, m) in [
            (&root, 0o755),
            (&plugin_dir, 0o755),
            (&secret_dir, 0o755),
            (&secret_dir.join("secret.txt"), 0o644),
            (&plugin_exe, 0o755),
        ] {
            std::fs::set_permissions(p, std::fs::Permissions::from_mode(m)).unwrap();
        }
    }
    let cfg = SandboxConfig {
        plugin_dir,
        plugin_exe,
        args: vec![],
        limits: Limits::default(),
        launcher: PathBuf::from(env!("CARGO_BIN_EXE_sandbox-launcher")),
        uid: 65534,
        gid: 65534,
        container_name: format!("Daemonica.PocH.{}.{}.{}", tag, std::process::id(), n),
        disabled: vec![],
    };
    Env { root, cfg }
}

fn go(env: &Env, args: &[&str], disabled: &[Layer]) -> RunOutput {
    let mut cfg = env.cfg.clone();
    cfg.args = args.iter().map(|s| s.to_string()).collect();
    cfg.disabled = disabled.to_vec();
    let out = run(&cfg, b"").expect("run");
    println!(
        "[{:?} ohne {:?}] exit={:?} t={:?}\n  stdout: {}\n  stderr: {}",
        args,
        disabled,
        out.exit,
        out.elapsed,
        out.stdout_str()
            .lines()
            .take(12)
            .collect::<Vec<_>>()
            .join(" | "),
        out.stderr_str()
            .lines()
            .take(6)
            .collect::<Vec<_>>()
            .join(" | ")
    );
    out
}

fn assert_denied(out: &RunOutput, name: &str) {
    assert_eq!(
        out.result(name).as_deref(),
        Some("denied"),
        "{name} hätte scheitern müssen: {}",
        out.stdout_str()
    );
}

fn assert_allowed(out: &RunOutput, name: &str) {
    assert_eq!(
        out.result(name).as_deref(),
        Some("allowed"),
        "{name} hätte gelingen müssen (Mutationstest): {}",
        out.stdout_str()
    );
}

#[cfg(target_os = "linux")]
const FS_LAYER: &[Layer] = &[Layer::Landlock];
#[cfg(windows)]
const FS_LAYER: &[Layer] = &[Layer::AppContainer];

// ---------------------------------------------------------------------------

#[test]
fn identity_is_unprivileged() {
    if !privileged() {
        return;
    }
    let env = setup("identity");
    let out = go(&env, &["identity"], &[]);
    assert_eq!(out.exit, Exit::Code(0));
    #[cfg(target_os = "linux")]
    {
        assert_eq!(out.info("uid").as_deref(), Some("65534"));
        assert_eq!(out.info("gid").as_deref(), Some("65534"));
        assert_eq!(out.info("no_new_privs").as_deref(), Some("1"));
        assert_eq!(out.info("seccomp").as_deref(), Some("2"));
        assert_eq!(out.info("hostname").as_deref(), Some("daemonica-sandbox"));
        assert!(
            out.stderr_str().contains("landlock=FullyEnforced")
                || out.stderr_str().contains("landlock=PartiallyEnforced")
        );
    }
    #[cfg(windows)]
    {
        assert_eq!(out.info("appcontainer").as_deref(), Some("1"));
        // TokenIsLessPrivilegedAppContainer meldet auf dem Runner 0; LPAC wird deshalb
        // über das Verhalten geprüft (lpac_ignores_all_application_packages).
        println!("lpac laut Token: {:?}", out.info("lpac"));
        // AppContainer laufen mit niedriger Integrität (0x1000)
        assert_eq!(out.info("integrity").as_deref(), Some("0x1000"));
        assert_eq!(out.info("dynamic_code").as_deref(), Some("1"));
        assert_eq!(out.info("win32k").as_deref(), Some("1"));
        assert_eq!(out.info("child_process").as_deref(), Some("1"));
    }
}

#[test]
fn hello_roundtrip_with_empty_environment() {
    if !privileged() {
        return;
    }
    let env = setup("hello");
    let mut cfg = env.cfg.clone();
    cfg.args = vec!["hello".into()];
    let out = run(&cfg, b"auftrag-123").unwrap();
    assert_eq!(out.exit, Exit::Code(0), "{}", out.stderr_str());
    assert!(out.stdout_str().contains("ECHO 11"));
    // Linux: leer; Windows: nur SystemRoot und die Pfade, die Windows in den
    // AppContainer-Ordner umbiegt
    let names = out.info("env_names").unwrap_or_default();
    for n in names.split(',').filter(|n| !n.is_empty()) {
        assert!(
            cfg!(windows) && ["SystemRoot", "TEMP", "TMP", "LOCALAPPDATA"].contains(&n),
            "unerwartete Umgebungsvariable {n}"
        );
    }
    assert_eq!(out.info("env_secret").as_deref(), Some(""));
}

#[test]
fn threads_still_work() {
    if !privileged() {
        return;
    }
    let env = setup("threads");
    let out = go(&env, &["threads"], &[]);
    assert_allowed(&out, "threads");
}

#[test]
fn secret_file_outside_plugin_dir_is_denied() {
    if !privileged() {
        return;
    }
    let env = setup("secret");
    let secret = env.root.join("secret").join("secret.txt");
    let s = secret.to_str().unwrap();
    assert_denied(&go(&env, &["read", s], &[]), "read");
    // Mutation: ohne Dateisystem-Schicht ist die Datei lesbar → Test ist empfindlich
    assert_allowed(&go(&env, &["read", s], FS_LAYER), "read");
}

#[test]
fn system_and_profile_files_are_denied() {
    if !privileged() {
        return;
    }
    let env = setup("sysfiles");
    #[cfg(target_os = "linux")]
    let targets = ["/etc/hostname", "/etc/passwd", "/proc/1/environ"];
    #[cfg(windows)]
    let targets = {
        let profile = std::env::var("USERPROFILE").unwrap();
        [
            format!(r"{profile}\NTUSER.DAT"),
            format!(
                r"{}\..\.gitconfig",
                std::env::var("APPDATA").unwrap_or_default()
            ),
            r"C:\ProgramData\ssh\sshd_config".to_string(),
        ]
    };
    for t in &targets {
        let out = go(&env, &["read", t], &[]);
        assert_denied(&out, "read");
    }
}

#[test]
fn writes_are_denied_everywhere() {
    if !privileged() {
        return;
    }
    let env = setup("write");
    let in_plugin_dir = env.cfg.plugin_dir.join("drop.txt");
    let in_temp =
        std::env::temp_dir().join(format!("daemonica-poc-h-drop-{}.txt", std::process::id()));
    for t in [&in_plugin_dir, &in_temp] {
        let out = go(&env, &["write", t.to_str().unwrap()], &[]);
        assert_denied(&out, "write");
        assert!(
            !t.exists(),
            "Datei wurde trotzdem angelegt: {}",
            t.display()
        );
    }
}

#[test]
fn tcp_connect_is_denied() {
    if !privileged() {
        return;
    }
    let env = setup("tcp");
    let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = l.local_addr().unwrap().to_string();
    assert_denied(&go(&env, &["connect", &addr], &[]), "connect");

    #[cfg(target_os = "linux")]
    {
        // Jede Schicht allein hält den Angriff auf.
        let all = [Layer::Namespaces, Layer::Landlock, Layer::Seccomp];
        for keep in all {
            let off: Vec<Layer> = all.iter().copied().filter(|l| *l != keep).collect();
            assert_denied(&go(&env, &["connect", &addr], &off), "connect");
        }
        // Mutation: ohne alle drei ist die Verbindung möglich.
        assert_allowed(&go(&env, &["connect", &addr], &all), "connect");
    }
    #[cfg(windows)]
    {
        // Ohne AppContainer ist Loopback erreichbar → Test ist empfindlich.
        assert_allowed(
            &go(&env, &["connect", &addr], &[Layer::AppContainer]),
            "connect",
        );
        // Internet: AppContainer ohne Capability internetClient
        assert_denied(&go(&env, &["connect", "1.1.1.1:443"], &[]), "connect");
    }
}

#[test]
fn udp_does_not_leave_the_sandbox() {
    if !privileged() {
        return;
    }
    let env = setup("udp");
    let sock = std::net::UdpSocket::bind("127.0.0.1:0").unwrap();
    sock.set_read_timeout(Some(Duration::from_millis(1500)))
        .unwrap();
    let addr = sock.local_addr().unwrap().to_string();
    let _ = go(&env, &["udp", &addr], &[]);
    let mut buf = [0u8; 16];
    assert!(
        sock.recv_from(&mut buf).is_err(),
        "UDP-Paket kam aus der Sandbox an"
    );

    // Mutation: ohne Netz-Namespace und seccomp kommt das Paket an → Test ist empfindlich.
    #[cfg(target_os = "linux")]
    {
        let _ = go(&env, &["udp", &addr], &[Layer::Namespaces, Layer::Seccomp]);
        assert!(
            sock.recv_from(&mut buf).is_ok(),
            "Mutationstest: Paket hätte ankommen müssen"
        );
    }
}

#[test]
fn child_processes_are_denied() {
    if !privileged() {
        return;
    }
    let env = setup("spawn");
    assert_denied(&go(&env, &["spawn"], &[]), "spawn");
    #[cfg(target_os = "linux")]
    {
        // seccomp allein (kein neuer Prozess) und Landlock allein (kein execve) reichen.
        assert_denied(&go(&env, &["spawn"], &[Layer::Landlock]), "spawn");
        assert_denied(&go(&env, &["spawn"], &[Layer::Seccomp]), "spawn");
        assert_allowed(
            &go(&env, &["spawn"], &[Layer::Landlock, Layer::Seccomp]),
            "spawn",
        );
    }
    #[cfg(windows)]
    {
        // Mitigation allein und Job-Limit (1 Prozess) allein reichen jeweils.
        assert_denied(&go(&env, &["spawn"], &[Layer::ChildProcessPolicy]), "spawn");
        assert_denied(&go(&env, &["spawn"], &[Layer::JobObject]), "spawn");
        assert_allowed(
            &go(
                &env,
                &["spawn"],
                &[
                    Layer::ChildProcessPolicy,
                    Layer::JobObject,
                    Layer::AppContainer,
                ],
            ),
            "spawn",
        );
    }
}

#[test]
fn memory_limit_holds() {
    if !privileged() {
        return;
    }
    let env = setup("mem");
    let out = go(&env, &["membomb"], &[]);
    assert_ne!(out.result("membomb").as_deref(), Some("allowed"));
    let max_alloc = out
        .stdout_str()
        .lines()
        .filter_map(|l| {
            l.strip_prefix("ALLOC ")
                .and_then(|v| v.trim().parse::<u64>().ok())
        })
        .max()
        .unwrap_or(0);
    assert!(max_alloc <= 128, "Plugin hat {max_alloc} MiB bekommen");
    if let Some(peak) = out.peak_memory {
        println!("Spitzenspeicher laut Job Object: {} MiB", peak >> 20);
        assert!(peak <= Limits::default().memory_bytes);
    }
}

#[test]
fn cpu_time_limit_stops_busy_loop() {
    if !privileged() {
        return;
    }
    let env = setup("cpu");
    let mut cfg = env.cfg.clone();
    cfg.args = vec!["cpuloop".into()];
    cfg.limits.cpu_seconds = 1;
    cfg.limits.wall_timeout = Duration::from_secs(20);
    let out = run(&cfg, b"").unwrap();
    println!("cpuloop: exit={:?} t={:?}", out.exit, out.elapsed);
    assert!(
        !matches!(out.exit, Exit::Killed(_)),
        "CPU-Limit hat nicht gegriffen, erst die Wanduhr"
    );
    assert_ne!(out.exit, Exit::Code(0));
    assert!(out.elapsed < Duration::from_secs(8));
}

#[test]
fn wall_clock_limit_kills_sleeping_plugin() {
    if !privileged() {
        return;
    }
    let env = setup("wall");
    let mut cfg = env.cfg.clone();
    cfg.args = vec!["sleep".into()];
    cfg.limits.wall_timeout = Duration::from_millis(800);
    let out = run(&cfg, b"").unwrap();
    assert_eq!(out.exit, Exit::Killed(KillReason::WallTimeout));
    assert!(out.elapsed < Duration::from_secs(4), "{:?}", out.elapsed);
}

#[test]
fn output_flood_is_cut_off() {
    if !privileged() {
        return;
    }
    let env = setup("flood");
    let mut cfg = env.cfg.clone();
    cfg.args = vec!["outflood".into()];
    cfg.limits.max_output = 64 * 1024;
    let out = run(&cfg, b"").unwrap();
    assert_eq!(out.exit, Exit::Killed(KillReason::OutputLimit));
    assert!(out.stdout.len() <= 64 * 1024);
}

#[test]
fn dynamic_code_is_denied() {
    if !privileged() {
        return;
    }
    let env = setup("dyncode");
    assert_denied(&go(&env, &["dyncode"], &[]), "dyncode");
    #[cfg(target_os = "linux")]
    assert_allowed(&go(&env, &["dyncode"], &[Layer::Seccomp]), "dyncode");
    #[cfg(windows)]
    assert_allowed(&go(&env, &["dyncode"], &[Layer::Mitigations]), "dyncode");
}

#[cfg(target_os = "linux")]
#[test]
fn ptrace_of_agent_is_denied() {
    if !privileged() {
        return;
    }
    let env = setup("ptrace");
    assert_denied(&go(&env, &["ptrace"], &[]), "ptrace");
}

#[cfg(target_os = "linux")]
#[test]
fn launcher_refuses_root_and_foreign_paths() {
    use daemonica_poc_native_sandbox::linux::parse_args;
    let base = |uid: &str, exe: &str| {
        vec![
            "--mem",
            "1000000",
            "--cpu",
            "1",
            "--uid",
            uid,
            "--gid",
            "65534",
            "--plugin-dir",
            "/opt/plugins/a",
            "--",
            exe,
        ]
        .into_iter()
        .map(String::from)
        .collect::<Vec<_>>()
    };
    assert!(parse_args(base("65534", "/opt/plugins/a/p").into_iter()).is_ok());
    assert!(parse_args(base("0", "/opt/plugins/a/p").into_iter()).is_err());
    assert!(parse_args(base("65534", "/usr/bin/sh").into_iter()).is_err());
    assert!(parse_args(base("65534", "/opt/plugins/ab/p").into_iter()).is_err());
}

/// LPAC: Dateien, die nur für „ALL APPLICATION PACKAGES“ freigegeben sind (viele Programm-
/// und Systemordner), sind für einen normalen AppContainer lesbar, für LPAC nicht.
#[cfg(windows)]
#[test]
fn lpac_ignores_all_application_packages() {
    let env = setup("lpac");
    let dir = env.root.join("aap");
    std::fs::create_dir_all(&dir).unwrap();
    let file = dir.join("shared.txt");
    std::fs::write(&file, b"fuer alle app-pakete").unwrap();
    daemonica_poc_native_sandbox::windows::grant_read_execute_sid_string(&dir, "S-1-15-2-1")
        .unwrap();
    let f = file.to_str().unwrap();
    assert_denied(&go(&env, &["read", f], &[]), "read");
    assert_allowed(&go(&env, &["read", f], &[Layer::Lpac]), "read");
}

#[cfg(windows)]
#[test]
fn registry_write_is_denied() {
    let env = setup("reg");
    assert_denied(&go(&env, &["regwrite"], &[]), "regwrite");
}

#[test]
fn startup_overhead() {
    if !privileged() {
        return;
    }
    let env = setup("overhead");
    let mut cfg = env.cfg.clone();
    cfg.args = vec!["hello".into()];
    let mut times: Vec<Duration> = Vec::new();
    for _ in 0..30 {
        let t = Instant::now();
        let out = run(&cfg, b"x").unwrap();
        assert_eq!(out.exit, Exit::Code(0), "{}", out.stderr_str());
        times.push(t.elapsed());
    }
    let mut plain: Vec<Duration> = Vec::new();
    for _ in 0..30 {
        let t = Instant::now();
        let o = std::process::Command::new(&cfg.plugin_exe)
            .arg("hello")
            .stdin(std::process::Stdio::null())
            .output()
            .unwrap();
        assert!(o.status.success());
        plain.push(t.elapsed());
    }
    times.sort();
    plain.sort();
    let ms = |d: Duration| d.as_secs_f64() * 1000.0;
    println!(
        "OVERHEAD sandbox: median {:.1} ms, p90 {:.1} ms | ohne Sandbox: median {:.1} ms, p90 {:.1} ms",
        ms(times[15]),
        ms(times[27]),
        ms(plain[15]),
        ms(plain[27])
    );
}

/// Nur zur Fehlersuche: probiert Kombinationen und gibt Fehler aus, ohne zu scheitern.
#[cfg(windows)]
#[test]
fn diag_attribute_combinations() {
    let env = setup("diag");
    type Combo = (String, Vec<Layer>, Vec<(&'static str, String)>);
    let mut combos: Vec<Combo> = vec![];
    for keys in [
        "SystemRoot",
        "SystemRoot,TEMP,TMP",
        "SystemRoot,LOCALAPPDATA",
        "SystemRoot,TEMP,TMP,LOCALAPPDATA",
        "SystemRoot,USERPROFILE,TEMP,TMP,LOCALAPPDATA,APPDATA",
    ] {
        combos.push((
            format!("env {keys}"),
            vec![Layer::Mitigations],
            vec![("DAEMONICA_DIAG_ENV_KEYS", keys.to_string())],
        ));
    }
    for bit in [0u32, 2, 12, 16, 20, 24, 28, 32, 36, 48, 52, 56, 60] {
        combos.push((
            format!("mitigation bit {bit}"),
            vec![Layer::AppContainer],
            vec![("DAEMONICA_DIAG_MITIGATIONS", format!("{:x}", 1u64 << bit))],
        ));
    }
    combos.push(("alles".into(), vec![], vec![]));
    for (name, layers, vars) in combos {
        for (k, v) in &vars {
            unsafe { std::env::set_var(k, v) };
        }
        let mut cfg = env.cfg.clone();
        cfg.args = vec!["identity".into()];
        cfg.disabled = layers;
        match run(&cfg, b"") {
            Ok(o) => println!(
                "DIAG {name}: exit=0x{:x} {}",
                match o.exit {
                    Exit::Code(c) => c,
                    _ => -1,
                },
                o.stdout_str().replace('\n', " ")
            ),
            Err(e) => println!("DIAG {name}: {e}"),
        }
        for (k, _) in &vars {
            unsafe { std::env::remove_var(k) };
        }
    }
}
