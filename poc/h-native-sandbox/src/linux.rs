//! Linux: Agent-Seite (`run`) und Starter-Seite (`launch`).
//!
//! Der Agent ist mehrthreadig. Nach einem `fork` in einem mehrthreadigen Prozess sind
//! nur wenige Funktionen sicher; Landlock und seccomp brauchen aber Speicher und mehrere
//! Systemaufrufe. Deshalb startet der Agent zuerst einen kleinen, eigenen Starter
//! (`sandbox-launcher`). Der ist einthreadig, setzt alle Schichten und ersetzt sich
//! dann per `execve` durch das Plugin. Prozess-ID und Pipes bleiben dieselben.

use crate::{Exit, KillReason, Layer, RunOutput, SandboxConfig, capture, feed};
use std::ffi::CString;
use std::os::unix::process::ExitStatusExt;
use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

pub fn run(cfg: &SandboxConfig, input: &[u8]) -> std::io::Result<RunOutput> {
    let mut cmd = Command::new(&cfg.launcher);
    cmd.env_clear()
        .arg("--mem")
        .arg(cfg.limits.memory_bytes.to_string())
        .arg("--cpu")
        .arg(cfg.limits.cpu_seconds.to_string())
        .arg("--uid")
        .arg(cfg.uid.to_string())
        .arg("--gid")
        .arg(cfg.gid.to_string())
        .arg("--plugin-dir")
        .arg(&cfg.plugin_dir);
    for l in &cfg.disabled {
        cmd.arg("--disable").arg(l.name());
    }
    cmd.arg("--").arg(&cfg.plugin_exe).args(&cfg.args);
    cmd.stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

    let start = Instant::now();
    let mut child = cmd.spawn()?;
    let overflow = Arc::new(AtomicBool::new(false));
    feed(child.stdin.take().expect("stdin"), input.to_vec());
    let out = capture(
        child.stdout.take().expect("stdout"),
        cfg.limits.max_output,
        overflow.clone(),
    );
    let err = capture(
        child.stderr.take().expect("stderr"),
        cfg.limits.max_output,
        overflow.clone(),
    );

    let exit = loop {
        if overflow.load(Ordering::SeqCst) {
            kill_group(child.id());
            let _ = child.wait();
            break Exit::Killed(KillReason::OutputLimit);
        }
        if start.elapsed() > cfg.limits.wall_timeout {
            kill_group(child.id());
            let _ = child.wait();
            break Exit::Killed(KillReason::WallTimeout);
        }
        if let Some(st) = child.try_wait()? {
            break match (st.code(), st.signal()) {
                (Some(c), _) => Exit::Code(c as i64),
                (None, Some(s)) => Exit::Signal(s),
                _ => Exit::Code(-1),
            };
        }
        std::thread::sleep(Duration::from_millis(2));
    };
    let elapsed = start.elapsed();
    let stdout = out.handle.join().unwrap_or_default();
    let stderr = err.handle.join().unwrap_or_default();
    Ok(RunOutput {
        exit,
        stdout,
        stderr,
        elapsed,
        peak_memory: None,
    })
}

fn kill_group(pid: u32) {
    // Der Starter ruft setsid() auf; Prozessgruppe = PID. Das Plugin kann keine
    // Kindprozesse erzeugen (seccomp), die Gruppe ist also nur zur Sicherheit.
    unsafe {
        libc::kill(-(pid as i32), libc::SIGKILL);
        libc::kill(pid as i32, libc::SIGKILL);
    }
}

// ---------------------------------------------------------------------------
// Starter

pub struct LaunchArgs {
    pub mem: u64,
    pub cpu: u64,
    pub uid: u32,
    pub gid: u32,
    pub plugin_dir: String,
    pub disabled: Vec<Layer>,
    pub exe: String,
    pub args: Vec<String>,
}

pub fn parse_args(mut it: impl Iterator<Item = String>) -> Result<LaunchArgs, String> {
    let mut a = LaunchArgs {
        mem: 0,
        cpu: 0,
        uid: u32::MAX,
        gid: u32::MAX,
        plugin_dir: String::new(),
        disabled: vec![],
        exe: String::new(),
        args: vec![],
    };
    let num = |v: Option<String>| -> Result<u64, String> {
        v.ok_or("Wert fehlt")?
            .parse::<u64>()
            .map_err(|e| e.to_string())
    };
    while let Some(k) = it.next() {
        match k.as_str() {
            "--mem" => a.mem = num(it.next())?,
            "--cpu" => a.cpu = num(it.next())?,
            "--uid" => a.uid = num(it.next())? as u32,
            "--gid" => a.gid = num(it.next())? as u32,
            "--plugin-dir" => a.plugin_dir = it.next().ok_or("Wert fehlt")?,
            "--disable" => {
                let v = it.next().ok_or("Wert fehlt")?;
                a.disabled
                    .push(Layer::parse(&v).ok_or(format!("unbekannte Schicht {v}"))?);
            }
            "--" => {
                a.exe = it.next().ok_or("Plugin fehlt")?;
                a.args = it.collect();
                break;
            }
            _ => return Err(format!("unbekanntes Argument {k}")),
        }
    }
    if a.mem == 0 || a.cpu == 0 || a.uid == u32::MAX || a.gid == u32::MAX {
        return Err("--mem, --cpu, --uid und --gid sind Pflicht".into());
    }
    if a.uid == 0 || a.gid == 0 {
        return Err("Plugin darf nicht als root laufen".into());
    }
    if a.plugin_dir.is_empty() || !Path::new(&a.exe).starts_with(&a.plugin_dir) {
        return Err("Plugin muss im Plugin-Verzeichnis liegen".into());
    }
    Ok(a)
}

fn errno() -> std::io::Error {
    std::io::Error::last_os_error()
}

fn check(rc: libc::c_int, what: &str) -> Result<(), String> {
    if rc != 0 {
        Err(format!("{what}: {}", errno()))
    } else {
        Ok(())
    }
}

/// Setzt alle Schichten und führt das Plugin aus. Kehrt nur bei Fehler zurück.
pub fn launch(a: &LaunchArgs) -> String {
    match apply(a) {
        Ok(()) => {}
        Err(e) => return e,
    }
    let exe = match CString::new(a.exe.as_str()) {
        Ok(c) => c,
        Err(e) => return e.to_string(),
    };
    let mut argv: Vec<CString> = vec![exe.clone()];
    for s in &a.args {
        match CString::new(s.as_str()) {
            Ok(c) => argv.push(c),
            Err(e) => return e.to_string(),
        }
    }
    let mut argv_p: Vec<*const libc::c_char> = argv.iter().map(|c| c.as_ptr()).collect();
    argv_p.push(std::ptr::null());
    let envp: [*const libc::c_char; 1] = [std::ptr::null()];
    unsafe {
        libc::execve(exe.as_ptr(), argv_p.as_ptr(), envp.as_ptr());
    }
    format!("execve: {}", errno())
}

fn on(a: &LaunchArgs, l: Layer) -> bool {
    !a.disabled.contains(&l)
}

fn apply(a: &LaunchArgs) -> Result<(), String> {
    // Eigene Sitzung und Prozessgruppe, damit der Agent alles auf einmal beenden kann.
    unsafe { libc::setsid() };

    // 1. Namespaces: eigenes Netz (nur ein abgeschaltetes Loopback), eigenes IPC, eigener
    //    Hostname. Benötigt root; der Agent-Dienst läuft als root.
    if on(a, Layer::Namespaces) {
        check(
            unsafe { libc::unshare(libc::CLONE_NEWNET | libc::CLONE_NEWIPC | libc::CLONE_NEWUTS) },
            "unshare",
        )?;
        let name = b"daemonica-sandbox";
        check(
            unsafe { libc::sethostname(name.as_ptr().cast(), name.len()) },
            "sethostname",
        )?;
    }

    // 2. rlimits
    if on(a, Layer::Rlimits) {
        let set = |res, soft: u64, hard: u64, what: &str| -> Result<(), String> {
            let lim = libc::rlimit {
                rlim_cur: soft,
                rlim_max: hard,
            };
            check(unsafe { libc::setrlimit(res, &lim) }, what)
        };
        set(libc::RLIMIT_AS, a.mem, a.mem, "RLIMIT_AS")?;
        // weich: SIGXCPU, hart (eine Sekunde später): SIGKILL
        set(libc::RLIMIT_CPU, a.cpu, a.cpu + 1, "RLIMIT_CPU")?;
        set(libc::RLIMIT_NOFILE, 32, 32, "RLIMIT_NOFILE")?;
        set(libc::RLIMIT_CORE, 0, 0, "RLIMIT_CORE")?;
        set(libc::RLIMIT_FSIZE, 1 << 20, 1 << 20, "RLIMIT_FSIZE")?;
        set(libc::RLIMIT_MEMLOCK, 0, 0, "RLIMIT_MEMLOCK")?;
        set(libc::RLIMIT_MSGQUEUE, 0, 0, "RLIMIT_MSGQUEUE")?;
    }

    // 3. Alle geerbten Dateideskriptoren außer stdin/stdout/stderr schließen.
    unsafe {
        libc::syscall(libc::SYS_close_range, 3u32, u32::MAX, 0u32);
    }

    // 4. Benutzerwechsel: Gruppen leeren, dann Gruppe, dann Benutzer. Danach sind alle
    //    Capabilities weg.
    if on(a, Layer::DropUser) {
        check(unsafe { libc::setgroups(0, std::ptr::null()) }, "setgroups")?;
        check(unsafe { libc::setresgid(a.gid, a.gid, a.gid) }, "setresgid")?;
        check(unsafe { libc::setresuid(a.uid, a.uid, a.uid) }, "setresuid")?;
        if unsafe { libc::setuid(0) } == 0 || unsafe { libc::geteuid() } != a.uid {
            return Err("Benutzerwechsel nicht wirksam".into());
        }
    }

    // 5. Keine neuen Rechte über setuid-Programme oder Datei-Capabilities.
    check(
        unsafe { libc::prctl(libc::PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) },
        "PR_SET_NO_NEW_PRIVS",
    )?;

    // 6. Landlock
    if on(a, Layer::Landlock) {
        let status = landlock_restrict(&a.plugin_dir)?;
        eprintln!("SANDBOX landlock={status}");
    }

    // 7. seccomp (zuletzt, damit die Schritte davor nicht selbst gefiltert werden)
    if on(a, Layer::Seccomp) {
        seccomp_apply()?;
        eprintln!("SANDBOX seccomp=on");
    }
    Ok(())
}

/// Dateisystem: Lesen und Ausführen nur im Plugin-Verzeichnis und in den
/// Systembibliotheken; Schreiben nirgends. Netz: kein TCP-Bind oder -Connect.
/// Scopes: keine Signale an Prozesse außerhalb, keine abstrakten Unix-Sockets außerhalb.
fn landlock_restrict(plugin_dir: &str) -> Result<String, String> {
    use landlock::{
        ABI, Access, AccessFs, AccessNet, CompatLevel, Compatible, Ruleset, RulesetAttr,
        RulesetCreatedAttr, Scope, path_beneath_rules,
    };
    // Höchste ABI, die diese Crate kennt; ältere Kernel erzwingen, was sie können.
    let abi = ABI::V6;
    let mut read_paths: Vec<&str> = vec![plugin_dir];
    for p in [
        "/lib",
        "/lib64",
        "/usr/lib",
        "/usr/lib64",
        "/etc/ld.so.cache",
    ] {
        if Path::new(p).exists() {
            read_paths.push(p);
        }
    }
    let status = Ruleset::default()
        .set_compatibility(CompatLevel::BestEffort)
        .handle_access(AccessFs::from_all(abi))
        .map_err(|e| e.to_string())?
        .handle_access(AccessNet::from_all(abi))
        .map_err(|e| e.to_string())?
        .scope(Scope::from_all(abi))
        .map_err(|e| e.to_string())?
        .create()
        .map_err(|e| e.to_string())?
        .add_rules(path_beneath_rules(&read_paths, AccessFs::from_read(abi)))
        .map_err(|e| e.to_string())?
        .restrict_self()
        .map_err(|e| e.to_string())?;
    Ok(format!("{:?}/{:?}", status.ruleset, status.landlock))
}

/// seccomp: Standard ist „erlauben“, gefährliche Aufrufe liefern EPERM. Eine reine
/// Erlaubnisliste ist für beliebige native Plugins kaum pflegbar (siehe README).
fn e<T>(r: Result<T, seccompiler::BackendError>) -> Result<T, String> {
    r.map_err(|e| e.to_string())
}

fn seccomp_apply() -> Result<(), String> {
    use seccompiler::{
        BpfProgram, SeccompAction, SeccompCmpArgLen as Len, SeccompCmpOp as Op,
        SeccompCondition as Cond, SeccompFilter, SeccompRule, TargetArch,
    };
    use std::collections::BTreeMap;

    let arch = if cfg!(target_arch = "x86_64") {
        TargetArch::x86_64
    } else if cfg!(target_arch = "aarch64") {
        TargetArch::aarch64
    } else {
        return Err("Architektur nicht unterstützt".into());
    };

    let mut deny: BTreeMap<i64, Vec<SeccompRule>> = BTreeMap::new();
    // unbedingt verboten
    let always: &[libc::c_long] = &[
        libc::SYS_ptrace,
        libc::SYS_process_vm_readv,
        libc::SYS_process_vm_writev,
        libc::SYS_mount,
        libc::SYS_umount2,
        libc::SYS_pivot_root,
        libc::SYS_chroot,
        libc::SYS_unshare,
        libc::SYS_setns,
        libc::SYS_bpf,
        libc::SYS_perf_event_open,
        libc::SYS_keyctl,
        libc::SYS_add_key,
        libc::SYS_request_key,
        libc::SYS_kexec_load,
        libc::SYS_kexec_file_load,
        libc::SYS_init_module,
        libc::SYS_finit_module,
        libc::SYS_delete_module,
        libc::SYS_reboot,
        libc::SYS_swapon,
        libc::SYS_swapoff,
        libc::SYS_acct,
        libc::SYS_userfaultfd,
        libc::SYS_io_uring_setup,
        libc::SYS_io_uring_enter,
        libc::SYS_io_uring_register,
        libc::SYS_open_by_handle_at,
        libc::SYS_name_to_handle_at,
        libc::SYS_fanotify_init,
        libc::SYS_sethostname,
        libc::SYS_setdomainname,
        libc::SYS_settimeofday,
        libc::SYS_clock_settime,
        libc::SYS_clock_adjtime,
        libc::SYS_adjtimex,
        libc::SYS_syslog,
        libc::SYS_quotactl,
        libc::SYS_vfork,
        libc::SYS_execveat,
        libc::SYS_pidfd_getfd,
        libc::SYS_memfd_secret,
        #[cfg(target_arch = "x86_64")]
        libc::SYS_fork,
        #[cfg(target_arch = "x86_64")]
        libc::SYS_iopl,
        #[cfg(target_arch = "x86_64")]
        libc::SYS_ioperm,
        #[cfg(target_arch = "x86_64")]
        libc::SYS_modify_ldt,
    ];
    for nr in always {
        deny.insert(*nr, vec![]);
    }
    // clone ohne CLONE_THREAD = neuer Prozess → verboten; Threads bleiben erlaubt.
    deny.insert(
        libc::SYS_clone,
        vec![e(SeccompRule::new(vec![e(Cond::new(
            0,
            Len::Qword,
            Op::MaskedEq(libc::CLONE_THREAD as u64),
            0,
        ))?]))?],
    );
    // Sockets nur für AF_UNIX (z. B. Namensauflösung über nscd); kein IP, Netlink, Packet.
    deny.insert(
        libc::SYS_socket,
        vec![e(SeccompRule::new(vec![e(Cond::new(
            0,
            Len::Dword,
            Op::Ne,
            libc::AF_UNIX as u64,
        ))?]))?],
    );
    // W^X: kein Speicher, der zugleich schreib- und ausführbar ist.
    let wx = (libc::PROT_WRITE | libc::PROT_EXEC) as u64;
    for (nr, arg) in [
        (libc::SYS_mmap, 2u8),
        (libc::SYS_mprotect, 2u8),
        (libc::SYS_pkey_mprotect, 2u8),
    ] {
        deny.insert(
            nr,
            vec![e(SeccompRule::new(vec![e(Cond::new(
                arg,
                Len::Qword,
                Op::MaskedEq(wx),
                wx,
            ))?]))?],
        );
    }
    let f1 = e(SeccompFilter::new(
        deny,
        SeccompAction::Allow,
        SeccompAction::Errno(libc::EPERM as u32),
        arch,
    ))?;
    // clone3 lässt sich nicht nach Flags filtern (Argumente liegen im Speicher).
    // ENOSYS lässt glibc auf clone zurückfallen, das oben gefiltert wird.
    let mut c3: BTreeMap<i64, Vec<SeccompRule>> = BTreeMap::new();
    c3.insert(libc::SYS_clone3, vec![]);
    let f2 = e(SeccompFilter::new(
        c3,
        SeccompAction::Allow,
        SeccompAction::Errno(libc::ENOSYS as u32),
        arch,
    ))?;
    let p1: BpfProgram = e(f1.try_into())?;
    let p2: BpfProgram = e(f2.try_into())?;
    seccompiler::apply_filter(&p2).map_err(|e| e.to_string())?;
    seccompiler::apply_filter(&p1).map_err(|e| e.to_string())?;
    Ok(())
}
