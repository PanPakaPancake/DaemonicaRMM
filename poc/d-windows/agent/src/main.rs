//! daemonica-poc-winsvc: PoC-D-Dienst und Testwerkzeug.
//!
//! Befehle (Windows):
//!   install     Dienst registrieren (LocalSystem, manueller Start)
//!   uninstall   Dienst stoppen, entfernen und Maschinenschlüssel löschen
//!   service-run Einstieg für den Dienststeuerungs-Manager (nicht direkt aufrufen)
//!   status      Als Benutzer-Client (Stellvertreter der GUI) den Dienst über die Pipe abfragen
//!   squat       Versuch, den Pipe-Namen selbst zu belegen (muss scheitern, solange der Dienst läuft)
//!   tpm-probe   Prüfen, ob ein TPM-Schlüssel angelegt werden kann
//!
//! Alle Ausgaben sind JSON-Zeilen auf stdout.

#[cfg(not(windows))]
fn main() {
    eprintln!("daemonica-poc-winsvc läuft nur unter Windows");
    std::process::exit(2);
}

#[cfg(windows)]
fn main() {
    win::main()
}

#[cfg(windows)]
mod win {
    use std::ffi::OsString;
    use std::sync::Arc;
    use std::time::Duration;

    use daemonica_poc_winsvc::cng::{CngKey, Provider};
    use daemonica_poc_winsvc::p256::P256Signer;
    use daemonica_poc_winsvc::pipe;
    use serde_json::{Value, json};
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use windows_service::service::{
        ServiceAccess, ServiceControl, ServiceControlAccept, ServiceErrorControl, ServiceExitCode,
        ServiceInfo, ServiceStartType, ServiceState, ServiceStatus, ServiceType,
    };
    use windows_service::service_control_handler::{self, ServiceControlHandlerResult};
    use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};
    use windows_service::{define_windows_service, service_dispatcher};

    const SERVICE_NAME: &str = "DaemonicaPocAgent";
    const KEY_NAME: &str = "DaemonicaRMM-PoC-Device";

    fn out(v: Value) {
        println!("{v}");
    }

    fn fail(msg: impl std::fmt::Display) -> ! {
        out(json!({ "error": msg.to_string() }));
        std::process::exit(1);
    }

    pub fn main() {
        let cmd = std::env::args().nth(1).unwrap_or_default();
        match cmd.as_str() {
            "install" => install().unwrap_or_else(|e| fail(e)),
            "uninstall" => uninstall().unwrap_or_else(|e| fail(e)),
            "service-run" => service_dispatcher::start(SERVICE_NAME, ffi_service_main)
                .unwrap_or_else(|e| fail(e)),
            "status" => client("status"),
            "bogus" => client("bogus-request"),
            "squat" => squat(),
            "tpm-probe" => tpm_probe(),
            _ => fail("usage: install | uninstall | status | squat | tpm-probe"),
        }
    }

    fn user_name() -> String {
        use windows_sys::Win32::System::WindowsProgramming::GetUserNameW;
        let mut buf = [0u16; 257];
        let mut len = buf.len() as u32;
        if unsafe { GetUserNameW(buf.as_mut_ptr(), &mut len) } == 0 {
            return "?".into();
        }
        String::from_utf16_lossy(&buf[..len.saturating_sub(1) as usize])
    }

    fn fingerprint(point: &[u8]) -> String {
        ring::digest::digest(&ring::digest::SHA256, point)
            .as_ref()
            .iter()
            .map(|b| format!("{b:02x}"))
            .collect()
    }

    // ------------------------------------------------------------ Installation

    fn install() -> Result<(), windows_service::Error> {
        let mgr = ServiceManager::local_computer(
            None::<&str>,
            ServiceManagerAccess::CONNECT | ServiceManagerAccess::CREATE_SERVICE,
        )?;
        let info = ServiceInfo {
            name: OsString::from(SERVICE_NAME),
            display_name: OsString::from("DaemonicaRMM PoC Agent"),
            service_type: ServiceType::OWN_PROCESS,
            start_type: ServiceStartType::OnDemand,
            error_control: ServiceErrorControl::Normal,
            executable_path: std::env::current_exe().map_err(windows_service::Error::Winapi)?,
            launch_arguments: vec![OsString::from("service-run")],
            dependencies: vec![],
            account_name: None, // LocalSystem
            account_password: None,
        };
        mgr.create_service(&info, ServiceAccess::QUERY_STATUS)?;
        out(json!({ "installed": SERVICE_NAME }));
        Ok(())
    }

    fn uninstall() -> Result<(), windows_service::Error> {
        let mgr = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)?;
        let svc = mgr.open_service(
            SERVICE_NAME,
            ServiceAccess::QUERY_STATUS | ServiceAccess::STOP | ServiceAccess::DELETE,
        )?;
        if svc.query_status()?.current_state != ServiceState::Stopped {
            let _ = svc.stop();
            for _ in 0..50 {
                if svc.query_status()?.current_state == ServiceState::Stopped {
                    break;
                }
                std::thread::sleep(Duration::from_millis(100));
            }
        }
        svc.delete()?;
        // Maschinenschlüssel des Dienstes entfernen (beide Anbieter versuchen).
        let mut deleted = vec![];
        for p in [Provider::Platform, Provider::Software] {
            if let Ok((k, created)) = CngKey::open_or_create(p, KEY_NAME, true)
                && k.delete().is_ok()
                && !created
            {
                deleted.push(p.name());
            }
        }
        out(json!({ "uninstalled": SERVICE_NAME, "keys_deleted": deleted }));
        Ok(())
    }

    // ------------------------------------------------------------ Dienst

    define_windows_service!(ffi_service_main, service_main);

    fn service_main(_args: Vec<OsString>) {
        let _ = run_service();
    }

    fn status(state: ServiceState) -> ServiceStatus {
        ServiceStatus {
            service_type: ServiceType::OWN_PROCESS,
            current_state: state,
            controls_accepted: if state == ServiceState::Running {
                ServiceControlAccept::STOP
            } else {
                ServiceControlAccept::empty()
            },
            exit_code: ServiceExitCode::Win32(0),
            checkpoint: 0,
            wait_hint: Duration::from_secs(5),
            process_id: None,
        }
    }

    fn run_service() -> Result<(), Box<dyn std::error::Error>> {
        let (stop_tx, mut stop_rx) = tokio::sync::watch::channel(false);
        let handle = service_control_handler::register(SERVICE_NAME, move |ev| match ev {
            ServiceControl::Stop => {
                let _ = stop_tx.send(true);
                ServiceControlHandlerResult::NoError
            }
            ServiceControl::Interrogate => ServiceControlHandlerResult::NoError,
            _ => ServiceControlHandlerResult::NotImplemented,
        })?;
        handle.set_service_status(status(ServiceState::StartPending))?;

        // Geräteschlüssel: TPM bevorzugt, sonst Software-KSP (Richtlinie ist offen, siehe README).
        let (key, created, tpm_error) =
            match CngKey::open_or_create(Provider::Platform, KEY_NAME, true) {
                Ok((k, c)) => (k, c, None),
                Err(e) => {
                    let (k, c) = CngKey::open_or_create(Provider::Software, KEY_NAME, true)?;
                    (k, c, Some(e.to_string()))
                }
            };
        let key = Arc::new(key);
        let info = Arc::new(json!({
            "service_user": user_name(),
            "pid": std::process::id(),
            "provider": key.provider.name(),
            "key_name": key.name,
            "key_created_now": created,
            "public_key_sha256": fingerprint(&key.public_point()),
            "tpm_error": tpm_error,
            "private_export": match key.try_export_private() {
                Ok(_) => "POSSIBLE".to_string(),
                Err(e) => format!("refused ({e})"),
            },
        }));

        let rt = tokio::runtime::Runtime::new()?;
        handle.set_service_status(status(ServiceState::Running))?;
        rt.block_on(async {
            let mut server = match pipe::create_server(true) {
                Ok(s) => s,
                Err(_) => return,
            };
            loop {
                tokio::select! {
                    _ = stop_rx.changed() => break,
                    r = server.connect() => {
                        if r.is_err() { continue; }
                        let conn = server;
                        server = match pipe::create_server(false) { Ok(s) => s, Err(_) => break };
                        let info = info.clone();
                        let key = key.clone();
                        tokio::spawn(async move { let _ = handle_client(conn, info, key).await; });
                    }
                }
            }
        });
        handle.set_service_status(status(ServiceState::Stopped))?;
        Ok(())
    }

    async fn handle_client(
        mut conn: tokio::net::windows::named_pipe::NamedPipeServer,
        info: Arc<Value>,
        key: Arc<CngKey>,
    ) -> std::io::Result<()> {
        let mut buf = vec![0u8; pipe::MAX_REQUEST];
        let n = tokio::time::timeout(Duration::from_secs(5), conn.read(&mut buf)).await??;
        let req = String::from_utf8_lossy(&buf[..n]).trim().to_string();
        let resp = match req.as_str() {
            "status" => {
                // Nachweis, dass der Dienst mit dem Schlüssel signieren kann.
                let mut v = (*info).clone();
                v["sign_ok"] = json!(key.sign_p1363(b"daemonica-poc").is_ok());
                v
            }
            _ => json!({ "error": "unknown request" }),
        };
        conn.write_all(resp.to_string().as_bytes()).await?;
        conn.flush().await?;
        Ok(())
    }

    // ------------------------------------------------------------ Client (Stellvertreter der GUI)

    fn client(req: &str) {
        use std::os::windows::io::AsRawHandle;
        let rt = tokio::runtime::Runtime::new().unwrap();
        rt.block_on(async {
            let mut c = None;
            for _ in 0..50 {
                match tokio::net::windows::named_pipe::ClientOptions::new().open(pipe::PIPE_NAME) {
                    Ok(x) => {
                        c = Some(x);
                        break;
                    }
                    Err(_) => tokio::time::sleep(Duration::from_millis(100)).await,
                }
            }
            let mut c = c.unwrap_or_else(|| fail("pipe not available"));
            let dacl =
                pipe::dacl_sddl(c.as_raw_handle() as _).unwrap_or_else(|e| format!("error: {e}"));
            c.write_all(req.as_bytes())
                .await
                .unwrap_or_else(|e| fail(e));
            let mut resp = String::new();
            c.read_to_string(&mut resp)
                .await
                .unwrap_or_else(|e| fail(e));
            let server: Value = serde_json::from_str(&resp).unwrap_or(json!({ "raw": resp }));
            out(json!({ "client_user": user_name(), "pipe_dacl": dacl, "server": server }));
        });
    }

    fn squat() {
        let rt = tokio::runtime::Runtime::new().unwrap();
        let _g = rt.enter();
        match pipe::create_server(true) {
            Ok(_) => out(json!({ "squat": "SUCCEEDED" })),
            Err(e) => out(json!({ "squat": "rejected", "os_error": e.raw_os_error() })),
        }
    }

    fn tpm_probe() {
        let name = format!("DaemonicaRMM-PoC-Probe-{}", std::process::id());
        match CngKey::open_or_create(Provider::Platform, &name, false) {
            Ok((k, _)) => {
                let export = k
                    .try_export_private()
                    .map(|_| "POSSIBLE")
                    .unwrap_or("refused");
                let sign = k.sign_p1363(b"probe").is_ok();
                let _ = k.delete();
                out(json!({ "tpm": "available", "private_export": export, "sign_ok": sign }));
            }
            Err(e) => out(json!({ "tpm": "unavailable", "error": e.to_string() })),
        }
    }
}
