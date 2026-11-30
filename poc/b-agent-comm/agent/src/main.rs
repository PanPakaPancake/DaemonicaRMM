//! PoC B – Testagent. Kein Produktcode.
//!
//! - Enrollment mit Einmal-Token: Schlüssel wird lokal erzeugt, nur der CSR geht an den Server.
//! - Sitzung über gRPC/HTTP2 (primär) oder WebSocket (Fallback) mit identischen Protobuf-Nachrichten.
//! - Wiederverbindung mit exponentiellem Backoff und Full Jitter.
//! - Befehle werden höchstens einmal ausgeführt: ausgeführte IDs + Ergebnis werden vor dem
//!   Senden der Rückmeldung persistiert und bei erneuter Zustellung nur erneut gemeldet.
//!
//! Aufruf: daemonica-poc-agent --grpc 127.0.0.1:PORT --ws 127.0.0.1:PORT --server-name localhost
//!         --ca ca.der --state DIR [--token T] [--transport auto|grpc|ws] [--probe-secs N]
//!         [--protocol-major N] [--claimed-device X]
//! Ausgabe: eine JSON-Zeile pro Ereignis auf stdout.

use std::collections::{BTreeMap, HashMap};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use futures_util::{SinkExt, StreamExt};
use prost::Message;
use rand::Rng;
use serde_json::json;
use tokio::sync::mpsc;
use tokio_stream::wrappers::ReceiverStream;

pub mod pb {
    tonic::include_proto!("daemonica.agent.v1");
}
use pb::{agent_message, server_message};

type BoxErr = Box<dyn std::error::Error + Send + Sync>;

fn log(event: &str, extra: serde_json::Value) {
    let mut v = json!({ "event": event });
    if let (Some(o), Some(e)) = (v.as_object_mut(), extra.as_object()) {
        for (k, val) in e {
            o.insert(k.clone(), val.clone());
        }
    }
    println!("{v}");
}

#[derive(Clone)]
struct Config {
    grpc: String,
    ws: String,
    server_name: String,
    ca_der: Vec<u8>,
    state: PathBuf,
    token: Option<String>,
    transport: String,
    probe: Duration,
    protocol_major: u32,
    claimed_device: String,
    backoff_base: Duration,
    backoff_max: Duration,
}

fn parse_args() -> Result<Config, BoxErr> {
    let mut m: HashMap<String, String> = HashMap::new();
    let args: Vec<String> = std::env::args().skip(1).collect();
    let mut i = 0;
    while i + 1 < args.len() {
        m.insert(
            args[i].trim_start_matches("--").to_string(),
            args[i + 1].clone(),
        );
        i += 2;
    }
    let get = |k: &str| m.get(k).cloned().ok_or_else(|| format!("missing --{k}"));
    Ok(Config {
        grpc: get("grpc")?,
        ws: get("ws")?,
        server_name: m
            .get("server-name")
            .cloned()
            .unwrap_or_else(|| "localhost".into()),
        ca_der: std::fs::read(get("ca")?)?,
        state: PathBuf::from(get("state")?),
        token: m.get("token").cloned(),
        transport: m.get("transport").cloned().unwrap_or_else(|| "auto".into()),
        probe: Duration::from_secs(
            m.get("probe-secs")
                .map(|s| s.parse())
                .transpose()?
                .unwrap_or(300),
        ),
        protocol_major: m
            .get("protocol-major")
            .map(|s| s.parse())
            .transpose()?
            .unwrap_or(1),
        claimed_device: m.get("claimed-device").cloned().unwrap_or_default(),
        backoff_base: Duration::from_millis(
            m.get("backoff-base-ms")
                .map(|s| s.parse())
                .transpose()?
                .unwrap_or(200),
        ),
        backoff_max: Duration::from_millis(
            m.get("backoff-max-ms")
                .map(|s| s.parse())
                .transpose()?
                .unwrap_or(5000),
        ),
    })
}

// ---------------------------------------------------------------- Zustand

struct State {
    dir: PathBuf,
    key_der: Vec<u8>,
    cert_der: Vec<u8>,
    /// Befehls-ID -> Ergebnis. Im Produkt: begrenzt, manipulationsgeschützt (PoC D).
    executed: BTreeMap<String, Outcome>,
}

#[derive(Clone)]
struct Outcome {
    ok: bool,
    out: Vec<u8>,
    /// Server hat das Ergebnis bestätigt. Unbestätigte Ergebnisse werden nach jedem
    /// Verbindungsaufbau erneut gemeldet; so klärt der Server auch den Status "unknown".
    acked: bool,
}

impl State {
    fn load(dir: &Path) -> State {
        let read = |n: &str| std::fs::read(dir.join(n)).unwrap_or_default();
        let mut executed = BTreeMap::new();
        if let Ok(s) = std::fs::read_to_string(dir.join("executed.json"))
            && let Ok(serde_json::Value::Object(o)) = serde_json::from_str::<serde_json::Value>(&s)
        {
            for (k, v) in o {
                let ok = v["ok"].as_bool().unwrap_or(false);
                let out = v["out"].as_str().unwrap_or("").as_bytes().to_vec();
                let acked = v["acked"].as_bool().unwrap_or(false);
                executed.insert(k, Outcome { ok, out, acked });
            }
        }
        State {
            dir: dir.to_path_buf(),
            key_der: read("key.der"),
            cert_der: read("cert.der"),
            executed,
        }
    }

    fn enrolled(&self) -> bool {
        !self.key_der.is_empty() && !self.cert_der.is_empty()
    }

    /// Schreibt atomar (temp + rename), bevor die Rückmeldung gesendet wird.
    fn persist_executed(&self) -> std::io::Result<()> {
        let mut o = serde_json::Map::new();
        for (k, r) in &self.executed {
            o.insert(
                k.clone(),
                json!({ "ok": r.ok, "out": String::from_utf8_lossy(&r.out), "acked": r.acked }),
            );
        }
        let tmp = self.dir.join("executed.json.tmp");
        std::fs::write(&tmp, serde_json::Value::Object(o).to_string())?;
        std::fs::rename(tmp, self.dir.join("executed.json"))
    }
}

fn to_pem(tag: &str, der: &[u8]) -> String {
    pem::encode(&pem::Pem::new(tag, der.to_vec()))
}

// ---------------------------------------------------------------- TLS

fn rustls_config(
    cfg: &Config,
    state: Option<&State>,
    alpn: &[u8],
) -> Result<Arc<rustls::ClientConfig>, BoxErr> {
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    let mut roots = rustls::RootCertStore::empty();
    roots.add(rustls::pki_types::CertificateDer::from(cfg.ca_der.clone()))?;
    let builder = rustls::ClientConfig::builder_with_provider(provider)
        .with_protocol_versions(&[&rustls::version::TLS13])?
        .with_root_certificates(roots);
    let mut c = match state {
        Some(s) => builder.with_client_auth_cert(
            vec![rustls::pki_types::CertificateDer::from(s.cert_der.clone())],
            rustls::pki_types::PrivateKeyDer::Pkcs8(s.key_der.clone().into()),
        )?,
        None => builder.with_no_client_auth(),
    };
    c.alpn_protocols = vec![alpn.to_vec()];
    Ok(Arc::new(c))
}

async fn grpc_channel(
    cfg: &Config,
    state: Option<&State>,
) -> Result<tonic::transport::Channel, BoxErr> {
    let mut tls = tonic::transport::ClientTlsConfig::new()
        .ca_certificate(tonic::transport::Certificate::from_pem(to_pem(
            "CERTIFICATE",
            &cfg.ca_der,
        )))
        .domain_name(cfg.server_name.clone());
    if let Some(s) = state {
        tls = tls.identity(tonic::transport::Identity::from_pem(
            to_pem("CERTIFICATE", &s.cert_der),
            to_pem("PRIVATE KEY", &s.key_der),
        ));
    }
    let ch = tonic::transport::Endpoint::from_shared(format!("https://{}", cfg.grpc))?
        .tls_config(tls)?
        .connect_timeout(Duration::from_secs(3))
        .http2_keep_alive_interval(Duration::from_secs(15))
        .keep_alive_while_idle(true)
        .connect()
        .await?;
    Ok(ch)
}

async fn ws_connect(
    cfg: &Config,
    state: Option<&State>,
    path: &str,
) -> Result<
    tokio_tungstenite::WebSocketStream<tokio_tungstenite::MaybeTlsStream<tokio::net::TcpStream>>,
    BoxErr,
> {
    let tcp = tokio::time::timeout(
        Duration::from_secs(3),
        tokio::net::TcpStream::connect(&cfg.ws),
    )
    .await??;
    let port = cfg.ws.rsplit(':').next().unwrap_or("443");
    let url = format!("wss://{}:{}{}", cfg.server_name, port, path);
    let connector = tokio_tungstenite::Connector::Rustls(rustls_config(cfg, state, b"http/1.1")?);
    let (ws, _) = tokio::time::timeout(
        Duration::from_secs(5),
        tokio_tungstenite::client_async_tls_with_config(url, tcp, None, Some(connector)),
    )
    .await??;
    Ok(ws)
}

// ---------------------------------------------------------------- Enrollment

async fn enroll(cfg: &Config) -> Result<State, BoxErr> {
    let token = cfg
        .token
        .clone()
        .ok_or("not enrolled and no --token given")?;
    let key = rcgen::KeyPair::generate_for(&rcgen::PKCS_ECDSA_P256_SHA256)?;
    let params = rcgen::CertificateParams::new(Vec::<String>::new())?;
    let csr = params.serialize_request(&key)?;
    let req = pb::EnrollRequest {
        token,
        csr_der: csr.der().to_vec(),
    };

    let resp = if cfg.transport == "ws" {
        enroll_ws(cfg, req).await?
    } else {
        match enroll_grpc(cfg, req.clone()).await {
            Ok(r) => r,
            Err(e) if cfg.transport == "auto" => {
                log("enroll_fallback", json!({ "error": e.to_string() }));
                enroll_ws(cfg, req).await?
            }
            Err(e) => return Err(e),
        }
    };
    std::fs::create_dir_all(&cfg.state)?;
    std::fs::write(cfg.state.join("key.der"), key.serialize_der())?;
    std::fs::write(cfg.state.join("cert.der"), &resp.certificate_der)?;
    log(
        "enrolled",
        json!({ "tenant": resp.tenant_id, "device": resp.device_id }),
    );
    Ok(State::load(&cfg.state))
}

async fn enroll_grpc(cfg: &Config, req: pb::EnrollRequest) -> Result<pb::EnrollResponse, BoxErr> {
    let ch = grpc_channel(cfg, None).await?;
    let mut c = pb::enrollment_service_client::EnrollmentServiceClient::new(ch);
    Ok(c.enroll(req).await?.into_inner())
}

async fn enroll_ws(cfg: &Config, req: pb::EnrollRequest) -> Result<pb::EnrollResponse, BoxErr> {
    let mut ws = ws_connect(cfg, None, "/v1/enroll").await?;
    ws.send(tokio_tungstenite::tungstenite::Message::Binary(
        req.encode_to_vec().into(),
    ))
    .await?;
    while let Some(m) = ws.next().await {
        if let tokio_tungstenite::tungstenite::Message::Binary(b) = m? {
            return Ok(pb::EnrollResponse::decode(b.as_ref())?);
        }
    }
    Err("enrollment rejected".into())
}

// ---------------------------------------------------------------- Sitzung (transportunabhängig)

enum End {
    /// Verbindung war aufgebaut und endete (Abbruch, Server schließt).
    Disconnected,
    /// Geplante Rückkehr zu gRPC (nur im WS-Modus).
    ProbeDue,
    /// Nicht behebbar: Zertifikat widerrufen oder Protokoll inkompatibel.
    Fatal(String),
}

async fn run_session<S>(
    cfg: &Config,
    state: &mut State,
    transport: &str,
    tx: mpsc::Sender<pb::AgentMessage>,
    mut rx: S,
    deadline: Option<tokio::time::Instant>,
) -> Result<End, BoxErr>
where
    S: futures_util::Stream<Item = Result<pb::ServerMessage, BoxErr>> + Unpin,
{
    let mid = || format!("{:032x}", rand::rng().random::<u128>());
    tx.send(pb::AgentMessage {
        message_id: mid(),
        body: Some(agent_message::Body::Hello(pb::Hello {
            protocol: Some(pb::ProtocolVersion {
                major: cfg.protocol_major,
                minor: 0,
            }),
            agent_version: "0.0.0-poc".into(),
            capabilities: vec!["command.echo".into()],
            claimed_device_id: cfg.claimed_device.clone(),
        })),
    })
    .await?;

    let first = tokio::time::timeout(Duration::from_secs(10), rx.next()).await?;
    let welcome = match first {
        Some(Ok(pb::ServerMessage {
            body: Some(server_message::Body::Welcome(w)),
            ..
        })) => w,
        Some(Ok(pb::ServerMessage {
            body: Some(server_message::Body::Error(e)),
            ..
        })) => {
            return Ok(End::Fatal(format!("{:?}", e.code())));
        }
        Some(Err(e)) => return Err(e),
        _ => return Err("no welcome".into()),
    };
    log(
        "connected",
        json!({ "transport": transport, "tenant": welcome.tenant_id, "device": welcome.device_id, "session": welcome.session_id }),
    );

    // Unbestätigte Ergebnisse erneut melden (z. B. Verbindung brach vor dem Ack ab).
    let unacked: Vec<(String, Outcome)> = state
        .executed
        .iter()
        .filter(|(_, r)| !r.acked)
        .map(|(k, r)| (k.clone(), r.clone()))
        .collect();
    for (id, r) in unacked {
        log("resync", json!({ "id": id }));
        let res = pb::AgentMessage {
            message_id: mid(),
            body: Some(agent_message::Body::CommandResult(pb::CommandResult {
                command_id: id,
                success: r.ok,
                output: r.out,
                replayed: true,
            })),
        };
        if tx.send(res).await.is_err() {
            return Ok(End::Disconnected);
        }
    }

    let mut hb = tokio::time::interval(Duration::from_millis(
        welcome.heartbeat_interval_ms.max(100) as u64,
    ));
    let far = tokio::time::Instant::now() + Duration::from_secs(365 * 24 * 3600);
    let probe_at = deadline.unwrap_or(far);
    loop {
        tokio::select! {
            _ = tokio::time::sleep_until(probe_at) => return Ok(End::ProbeDue),
            _ = hb.tick() => {
                let ms = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)?.as_millis() as i64;
                if tx.send(pb::AgentMessage { message_id: mid(), body: Some(agent_message::Body::Heartbeat(pb::Heartbeat { sent_unix_ms: ms })) }).await.is_err() {
                    return Ok(End::Disconnected);
                }
            }
            msg = rx.next() => {
                let msg = match msg { Some(Ok(m)) => m, _ => return Ok(End::Disconnected) };
                match msg.body {
                    Some(server_message::Body::Command(c)) => {
                        let (ok, out, replayed) = match state.executed.get(&c.id) {
                            Some(r) => {
                                log("dedup", json!({ "id": c.id }));
                                (r.ok, r.out.clone(), true)
                            }
                            None => {
                                let now_ms = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)?.as_millis() as i64;
                                // Abgelaufene Befehle nie ausführen (zweite Schutzschicht neben dem Server;
                                // hängt von der Uhr des Geräts ab).
                                let (ok, out) = if c.expires_unix_ms > 0 && now_ms >= c.expires_unix_ms {
                                    log("rejected_expired", json!({ "id": c.id }));
                                    (false, b"expired".to_vec())
                                } else {
                                    // "Ausführung": echo
                                    log("executed", json!({ "id": c.id, "kind": c.kind, "transport": transport }));
                                    (true, c.payload.clone())
                                };
                                state.executed.insert(c.id.clone(), Outcome { ok, out: out.clone(), acked: false });
                                state.persist_executed()?; // erst speichern, dann melden
                                (ok, out, false)
                            }
                        };
                        let res = pb::AgentMessage { message_id: mid(), body: Some(agent_message::Body::CommandResult(pb::CommandResult { command_id: c.id, success: ok, output: out, replayed })) };
                        if tx.send(res).await.is_err() { return Ok(End::Disconnected); }
                    }
                    Some(server_message::Body::Ack(a)) => {
                        if let Some(r) = state.executed.get_mut(&a.command_id)
                            && !r.acked
                        {
                            r.acked = true;
                            state.persist_executed()?;
                        }
                        log("acked", json!({ "id": a.command_id }));
                    }
                    Some(server_message::Body::Error(e)) => return Ok(End::Fatal(format!("{:?}", e.code()))),
                    _ => {}
                }
            }
        }
    }
}

async fn session_grpc(cfg: &Config, state: &mut State) -> Result<End, BoxErr> {
    let ch = grpc_channel(cfg, Some(state)).await?;
    let mut client = pb::agent_gateway_service_client::AgentGatewayServiceClient::new(ch);
    let (tx, rx) = mpsc::channel::<pb::AgentMessage>(64);
    // Hello vor dem Aufbau puffern, damit der Stream sofort Daten hat.
    let (tx2, rx2) = (tx.clone(), ReceiverStream::new(rx));
    let resp = client.session(rx2).await?;
    let inbound = resp
        .into_inner()
        .map(|r| r.map_err(|e| Box::new(e) as BoxErr));
    run_session(cfg, state, "grpc", tx2, Box::pin(inbound), None).await
}

async fn session_ws(
    cfg: &Config,
    state: &mut State,
    deadline: Option<tokio::time::Instant>,
) -> Result<End, BoxErr> {
    let ws = ws_connect(cfg, Some(state), "/v1/agent").await?;
    let (mut sink, stream) = ws.split();
    let (tx, mut rx) = mpsc::channel::<pb::AgentMessage>(64);
    let writer = tokio::spawn(async move {
        while let Some(m) = rx.recv().await {
            if sink
                .send(tokio_tungstenite::tungstenite::Message::Binary(
                    m.encode_to_vec().into(),
                ))
                .await
                .is_err()
            {
                break;
            }
        }
        let _ = sink.close().await;
    });
    let inbound = stream.filter_map(|m| async move {
        match m {
            Ok(tokio_tungstenite::tungstenite::Message::Binary(b)) => {
                Some(pb::ServerMessage::decode(b.as_ref()).map_err(|e| Box::new(e) as BoxErr))
            }
            Ok(tokio_tungstenite::tungstenite::Message::Close(_)) | Err(_) => {
                Some(Err("ws closed".into()))
            }
            _ => None,
        }
    });
    let r = run_session(cfg, state, "ws", tx, Box::pin(inbound), deadline).await;
    writer.abort();
    r
}

// ---------------------------------------------------------------- Hauptschleife

#[tokio::main]
async fn main() {
    let cfg = match parse_args() {
        Ok(c) => c,
        Err(e) => {
            log("fatal", json!({ "error": e.to_string() }));
            std::process::exit(2);
        }
    };
    let mut state = State::load(&cfg.state);
    while !state.enrolled() {
        match enroll(&cfg).await {
            Ok(s) => state = s,
            Err(e) => {
                log("enroll_failed", json!({ "error": e.to_string() }));
                std::process::exit(3); // Einmal-Token verbraucht oder ungültig: kein Retry
            }
        }
    }

    let mut on_ws = cfg.transport == "ws";
    let mut grpc_failures = 0u32;
    let mut attempt = 0u32;
    loop {
        let use_ws = on_ws;
        let transport = if use_ws { "ws" } else { "grpc" };
        log(
            "connecting",
            json!({ "transport": transport, "attempt": attempt }),
        );
        let deadline = if use_ws && cfg.transport == "auto" {
            Some(tokio::time::Instant::now() + cfg.probe)
        } else {
            None
        };
        let res = if use_ws {
            session_ws(&cfg, &mut state, deadline).await
        } else {
            session_grpc(&cfg, &mut state).await
        };
        match res {
            Ok(End::Fatal(reason)) => {
                log("fatal", json!({ "reason": reason }));
                std::process::exit(4);
            }
            Ok(End::ProbeDue) => {
                log("probe_grpc", json!({}));
                on_ws = false;
                grpc_failures = 2; // genau ein gRPC-Versuch, dann sofort zurück zu WS
                attempt = 0;
                continue;
            }
            Ok(End::Disconnected) => {
                log("disconnected", json!({ "transport": transport }));
                attempt = 0;
                if !use_ws {
                    grpc_failures = 0;
                }
            }
            Err(e) => {
                log(
                    "connect_failed",
                    json!({ "transport": transport, "error": e.to_string() }),
                );
                attempt += 1;
                if !use_ws && cfg.transport == "auto" {
                    grpc_failures += 1;
                    if grpc_failures >= 3 {
                        log("fallback", json!({ "to": "ws" }));
                        on_ws = true;
                        continue; // Fallback ohne zusätzliche Wartezeit
                    }
                }
            }
        }
        // Exponentieller Backoff mit Full Jitter.
        let cap = cfg
            .backoff_max
            .min(cfg.backoff_base * 2u32.saturating_pow(attempt.min(16)));
        let wait = Duration::from_millis(rand::rng().random_range(0..=cap.as_millis() as u64));
        log(
            "backoff",
            json!({ "ms": wait.as_millis() as u64, "cap_ms": cap.as_millis() as u64 }),
        );
        tokio::time::sleep(wait).await;
    }
}
