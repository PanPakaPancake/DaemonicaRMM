//! `sandbox-launcher`: setzt unter Linux alle Schutzschichten und ersetzt sich dann
//! per `execve` durch das Plugin. Unter Windows nicht benötigt (der Agent startet den
//! Prozess dort direkt mit Attributliste).

#[cfg(target_os = "linux")]
fn main() {
    use daemonica_poc_native_sandbox::linux;
    let a = match linux::parse_args(std::env::args().skip(1)) {
        Ok(a) => a,
        Err(e) => {
            eprintln!("launcher: {e}");
            std::process::exit(125);
        }
    };
    let e = linux::launch(&a);
    eprintln!("launcher: {e}");
    std::process::exit(125);
}

#[cfg(not(target_os = "linux"))]
fn main() {
    eprintln!("sandbox-launcher wird nur unter Linux benötigt");
    std::process::exit(125);
}
