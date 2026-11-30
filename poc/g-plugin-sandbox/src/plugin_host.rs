//! Kindprozess: führt genau ein bereits geprüftes Plugin aus.
//! Eingabe: `HostRequest` als JSON auf stdin. Ausgabe: `HostResponse` auf stdout.

use daemonica_poc_plugin_sandbox::{HostRequest, HostResponse, SandboxError, run_in_sandbox};
use std::io::{Read, Write};

fn main() {
    let mut buf = Vec::new();
    // Paketgröße ist bereits geprüft; Hex verdoppelt sie, plus Manifest.
    let limit = (daemonica_poc_plugin_sandbox::MAX_WASM_BYTES * 2 + 64 * 1024) as u64;
    let resp = match std::io::stdin().take(limit).read_to_end(&mut buf) {
        Err(e) => HostResponse::Err("Host".into(), format!("stdin: {e}")),
        Ok(_) => match serde_json::from_slice::<HostRequest>(&buf) {
            Err(e) => HostResponse::Err("Host".into(), format!("request: {e}")),
            Ok(req) => match hex::decode(&req.wasm_hex) {
                Err(_) => HostResponse::Err("Host".into(), "wasm hex".into()),
                Ok(wasm) => match run_in_sandbox(&req.manifest, &wasm) {
                    Ok(o) => HostResponse::Ok(o),
                    Err(e) => {
                        let (k, m) = match e {
                            SandboxError::Rejected(m) => ("Rejected", m),
                            SandboxError::Limit(m) => ("Limit", m),
                            SandboxError::Failed(m) => ("Failed", m),
                            SandboxError::Host(m) => ("Host", m),
                        };
                        HostResponse::Err(k.into(), m)
                    }
                },
            },
        },
    };
    let out = serde_json::to_vec(&resp).unwrap_or_default();
    let _ = std::io::stdout().write_all(&out);
}
