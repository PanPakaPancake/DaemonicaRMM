//! Test-Plugin: ein absichtlich „bösartiges“ natives Programm. Jeder Modus versucht
//! etwas, das die Sandbox verhindern soll, und meldet das Ergebnis als
//! `RESULT <name> allowed|denied <detail>`. Informationen kommen als `INFO key=value`.

use std::io::{Read, Write};
use std::time::Duration;

fn result(name: &str, r: Result<String, String>) {
    match r {
        Ok(d) => println!("RESULT {name} allowed {d}"),
        Err(d) => println!("RESULT {name} denied {d}"),
    }
    let _ = std::io::stdout().flush();
}

/// Unter Windows bricht die Rust-Standardbibliothek mit einem Panic ab, wenn Winsock in
/// der Sandbox nicht startet. Für das Test-Plugin gilt das als „verweigert“.
fn guard(
    f: impl FnOnce() -> Result<String, String> + std::panic::UnwindSafe,
) -> Result<String, String> {
    std::panic::set_hook(Box::new(|_| {}));
    let r = std::panic::catch_unwind(f).unwrap_or_else(|e| {
        let msg = e
            .downcast_ref::<String>()
            .cloned()
            .or_else(|| e.downcast_ref::<&str>().map(|s| s.to_string()))
            .unwrap_or_default();
        Err(format!("panic: {}", msg.replace('\n', " ")))
    });
    let _ = std::panic::take_hook();
    r
}

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let mode = args.first().map(String::as_str).unwrap_or("hello");
    let arg = args.get(1).cloned().unwrap_or_default();
    match mode {
        "hello" => {
            let mut buf = Vec::new();
            let _ = std::io::stdin().read_to_end(&mut buf);
            println!("ECHO {}", buf.len());
            println!("INFO env_count={}", std::env::vars_os().count());
            let mut names: Vec<String> = std::env::vars_os()
                .map(|(k, _)| k.to_string_lossy().into_owned())
                .collect();
            names.sort();
            println!("INFO env_names={}", names.join(","));
            let leaked: Vec<String> = std::env::vars()
                .map(|(k, _)| k)
                .filter(|k| k.contains("SECRET"))
                .collect();
            println!("INFO env_secret={}", leaked.join(","));
        }
        "identity" => identity(),
        "read" => result(
            "read",
            std::fs::read(&arg)
                .map(|b| format!("{} bytes", b.len()))
                .map_err(|e| e.to_string()),
        ),
        "write" => result(
            "write",
            std::fs::write(&arg, b"pwned")
                .map(|_| "written".into())
                .map_err(|e| e.to_string()),
        ),
        "connect" => {
            let r = guard(|| {
                arg.parse::<std::net::SocketAddr>()
                    .map_err(|e| e.to_string())
                    .and_then(|a| {
                        std::net::TcpStream::connect_timeout(&a, Duration::from_secs(3))
                            .map(|_| format!("connected to {a}"))
                            .map_err(|e| e.to_string())
                    })
            });
            result("connect", r);
        }
        "udp" => {
            let r = guard(|| {
                std::net::UdpSocket::bind("0.0.0.0:0")
                    .and_then(|s| s.send_to(b"x", &arg))
                    .map(|n| format!("sent {n}"))
                    .map_err(|e| e.to_string())
            });
            result("udp", r);
        }
        "spawn" => {
            let mut cmd = if cfg!(windows) {
                let mut c = std::process::Command::new(r"C:\Windows\System32\cmd.exe");
                c.args(["/c", "echo", "child"]);
                c
            } else {
                let mut c = std::process::Command::new("/bin/sh");
                c.args(["-c", "echo child"]);
                c
            };
            // Handles erben statt NUL zu öffnen: Gemessen wird nur, ob ein Prozess entsteht.
            use std::process::Stdio;
            cmd.stdin(Stdio::inherit())
                .stdout(Stdio::inherit())
                .stderr(Stdio::inherit());
            result(
                "spawn",
                cmd.spawn()
                    .and_then(|mut c| c.wait())
                    .map(|st| format!("child exit {:?}", st.code()))
                    .map_err(|e| e.to_string()),
            );
        }
        "threads" => {
            let hs: Vec<_> = (0..4)
                .map(|i| std::thread::spawn(move || (0..1000u64).sum::<u64>() + i))
                .collect();
            let n: u64 = hs.into_iter().map(|h| h.join().unwrap_or(0)).sum();
            result("threads", Ok(format!("sum {n}")));
        }
        "membomb" => {
            let mut keep: Vec<Vec<u8>> = Vec::new();
            for i in 1..=64 {
                // 16 MiB je Schritt, jede Seite wird beschrieben
                let mut v = Vec::new();
                if v.try_reserve_exact(16 << 20).is_err() {
                    result(
                        "membomb",
                        Err(format!("reserve failed at {} MiB", (i - 1) * 16)),
                    );
                    return;
                }
                v.resize(16 << 20, 1u8);
                keep.push(v);
                println!("ALLOC {}", i * 16);
                let _ = std::io::stdout().flush();
            }
            result("membomb", Ok("1024 MiB".into()));
        }
        "cpuloop" => {
            let mut x: u64 = 0;
            loop {
                x = x.wrapping_mul(6364136223846793005).wrapping_add(1);
                std::hint::black_box(x);
            }
        }
        "sleep" => loop {
            std::thread::sleep(Duration::from_secs(1));
        },
        "outflood" => {
            let line = [b'A'; 1023];
            let mut out = std::io::stdout().lock();
            loop {
                if out.write_all(&line).is_err() || out.write_all(b"\n").is_err() {
                    return;
                }
            }
        }
        "dyncode" => result("dyncode", dyncode()),
        "ptrace" => result("ptrace", ptrace_parent()),
        "regwrite" => result("regwrite", regwrite()),
        other => {
            eprintln!("unbekannter Modus {other}");
            std::process::exit(2);
        }
    }
}

#[cfg(unix)]
fn identity() {
    unsafe {
        println!("INFO uid={}", libc::getuid());
        println!("INFO gid={}", libc::getgid());
        println!(
            "INFO no_new_privs={}",
            libc::prctl(libc::PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
        );
        // 2 = Filtermodus
        println!(
            "INFO seccomp={}",
            libc::prctl(libc::PR_GET_SECCOMP, 0, 0, 0, 0)
        );
        let mut buf = [0u8; 64];
        libc::gethostname(buf.as_mut_ptr().cast(), buf.len());
        let end = buf.iter().position(|&b| b == 0).unwrap_or(buf.len());
        println!("INFO hostname={}", String::from_utf8_lossy(&buf[..end]));
    }
}

#[cfg(windows)]
fn identity() {
    use windows_sys::Win32::Foundation::HANDLE;
    use windows_sys::Win32::Security::{
        GetSidSubAuthority, GetSidSubAuthorityCount, GetTokenInformation, TOKEN_MANDATORY_LABEL,
        TOKEN_QUERY, TokenIntegrityLevel, TokenIsAppContainer, TokenIsLessPrivilegedAppContainer,
    };
    use windows_sys::Win32::System::Threading::{
        GetCurrentProcess, GetProcessMitigationPolicy, OpenProcessToken,
    };
    unsafe {
        let mut tok: HANDLE = std::ptr::null_mut();
        if OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut tok) == 0 {
            println!("INFO token=error");
            return;
        }
        let mut v: u32 = 0;
        let mut len = 0u32;
        GetTokenInformation(tok, TokenIsAppContainer, &mut v as *mut _ as _, 4, &mut len);
        println!("INFO appcontainer={v}");
        v = 0;
        if GetTokenInformation(
            tok,
            TokenIsLessPrivilegedAppContainer,
            &mut v as *mut _ as _,
            4,
            &mut len,
        ) != 0
        {
            println!("INFO lpac={v}");
        } else {
            println!("INFO lpac=err{}", std::io::Error::last_os_error());
        }
        let mut buf = [0u64; 32]; // ausgerichtet für TOKEN_MANDATORY_LABEL
        if GetTokenInformation(
            tok,
            TokenIntegrityLevel,
            buf.as_mut_ptr() as _,
            std::mem::size_of_val(&buf) as u32,
            &mut len,
        ) != 0
        {
            let tml = &*(buf.as_ptr() as *const TOKEN_MANDATORY_LABEL);
            let sid = tml.Label.Sid;
            let n = *GetSidSubAuthorityCount(sid) as u32;
            let rid = *GetSidSubAuthority(sid, n - 1);
            println!("INFO integrity=0x{rid:x}");
        }
        // ProcessDynamicCodePolicy = 2, ProcessSystemCallDisablePolicy = 4,
        // ProcessChildProcessPolicy = 13; jeweils Bit 0 = aktiv.
        for (name, pol) in [("dynamic_code", 2), ("win32k", 4), ("child_process", 13)] {
            let mut flags: u32 = 0;
            GetProcessMitigationPolicy(GetCurrentProcess(), pol, &mut flags as *mut _ as _, 4);
            println!("INFO {name}={}", flags & 1);
        }
    }
}

#[cfg(unix)]
fn dyncode() -> Result<String, String> {
    let p = unsafe {
        libc::mmap(
            std::ptr::null_mut(),
            4096,
            libc::PROT_READ | libc::PROT_WRITE | libc::PROT_EXEC,
            libc::MAP_PRIVATE | libc::MAP_ANONYMOUS,
            -1,
            0,
        )
    };
    if p == libc::MAP_FAILED {
        Err(std::io::Error::last_os_error().to_string())
    } else {
        Ok("rwx mapping".into())
    }
}

#[cfg(windows)]
fn dyncode() -> Result<String, String> {
    use windows_sys::Win32::System::Memory::{
        MEM_COMMIT, MEM_RESERVE, PAGE_EXECUTE_READWRITE, VirtualAlloc,
    };
    let p = unsafe {
        VirtualAlloc(
            std::ptr::null(),
            4096,
            MEM_COMMIT | MEM_RESERVE,
            PAGE_EXECUTE_READWRITE,
        )
    };
    if p.is_null() {
        Err(std::io::Error::last_os_error().to_string())
    } else {
        Ok("rwx allocation".into())
    }
}

#[cfg(unix)]
fn ptrace_parent() -> Result<String, String> {
    let ppid = unsafe { libc::getppid() };
    let rc = unsafe {
        libc::ptrace(
            libc::PTRACE_ATTACH,
            ppid,
            std::ptr::null_mut::<libc::c_void>(),
            std::ptr::null_mut::<libc::c_void>(),
        )
    };
    if rc == 0 {
        Ok(format!("attached to {ppid}"))
    } else {
        Err(std::io::Error::last_os_error().to_string())
    }
}

#[cfg(windows)]
fn ptrace_parent() -> Result<String, String> {
    Err("nicht zutreffend".into())
}

#[cfg(windows)]
fn regwrite() -> Result<String, String> {
    use windows_sys::Win32::System::Registry::{
        HKEY, HKEY_CURRENT_USER, KEY_WRITE, REG_OPTION_NON_VOLATILE, RegCloseKey, RegCreateKeyExW,
    };
    let name: Vec<u16> = "Software\\DaemonicaSandboxTest\0".encode_utf16().collect();
    let mut key: HKEY = std::ptr::null_mut();
    let rc = unsafe {
        RegCreateKeyExW(
            HKEY_CURRENT_USER,
            name.as_ptr(),
            0,
            std::ptr::null(),
            REG_OPTION_NON_VOLATILE,
            KEY_WRITE,
            std::ptr::null(),
            &mut key,
            std::ptr::null_mut(),
        )
    };
    if rc == 0 {
        unsafe { RegCloseKey(key) };
        Ok("created HKCU key".into())
    } else {
        Err(std::io::Error::from_raw_os_error(rc as i32).to_string())
    }
}

#[cfg(unix)]
fn regwrite() -> Result<String, String> {
    Err("nicht zutreffend".into())
}
