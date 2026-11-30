//! PoC G – Positiv- und Angriffstests für die Plugin-Sandbox.

use daemonica_poc_plugin_sandbox::*;
use ed25519_dalek::{Signer, SigningKey};
use std::path::Path;
use std::time::{Duration, Instant};

const PUB: &str = "test-publisher";

fn key() -> SigningKey {
    SigningKey::from_bytes(&[7u8; 32])
}

fn manifest(caps: &[&str], target: &str) -> String {
    let caps: Vec<String> = caps.iter().map(|s| format!("\"{s}\"")).collect();
    format!(
        r#"{{"name":"t","version":"1.0.0","target":"{target}","capabilities":[{}],
            "limits":{{"fuel":50000000,"memory_bytes":2097152,"wall_ms":1000,"output_bytes":4096}}}}"#,
        caps.join(",")
    )
}

fn package(manifest: &str, wat_src: &str, k: &SigningKey) -> Package {
    let wasm = wat::parse_str(wat_src).expect("wat");
    let sig = k.sign(&package_digest(manifest, &wasm));
    Package {
        manifest: manifest.to_string(),
        wasm,
        publisher: PUB.into(),
        signature: sig.to_bytes().to_vec(),
    }
}

fn trust_for(pkgs: &[&Package]) -> TrustStore {
    let mut t = TrustStore::default();
    t.publishers.insert(PUB.into(), key().verifying_key());
    for p in pkgs {
        t.approved
            .insert(hex::encode(package_digest(&p.manifest, &p.wasm)));
    }
    t
}

/// Richtlinie mit praktisch unbegrenztem Fuel, um die Zeitgrenzen einzeln zu prüfen.
fn policy_unlimited_fuel() -> HostPolicy {
    let mut p = HostPolicy::endpoint();
    p.max.fuel = u64::MAX / 2;
    p
}

fn host() -> &'static Path {
    Path::new(env!("CARGO_BIN_EXE_plugin-host"))
}

/// Prüfen und isoliert ausführen, wie es der Agent tun würde.
fn run(caps: &[&str], wat_src: &str) -> Result<Output, SandboxError> {
    let m = manifest(caps, "endpoint");
    let p = package(&m, wat_src, &key());
    let v = verify(&p, &trust_for(&[&p]), &HostPolicy::endpoint())?;
    run_isolated(&v, host(), Isolation::default())
}

const GOOD: &str = r#"
(module
  (import "daemonica" "log" (func $log (param i32 i32)))
  (import "daemonica" "emit_metric" (func $metric (param i32 i32 f64)))
  (import "daemonica" "hostname" (func $host (param i32 i32) (result i32)))
  (memory (export "memory") 1)
  (data (i32.const 0) "hello from plugin")
  (data (i32.const 32) "cpu.load")
  (func (export "run") (result i32)
    (call $log (i32.const 0) (i32.const 17))
    (call $metric (i32.const 32) (i32.const 8) (f64.const 0.42))
    (drop (call $host (i32.const 100) (i32.const 200)))
    (i32.const 0)))
"#;

#[test]
fn good_plugin_runs_isolated_with_granted_capabilities() {
    let out = run(&["log", "metrics", "device.hostname"], GOOD).expect("run");
    assert_eq!(out.logs, vec!["hello from plugin".to_string()]);
    assert_eq!(out.metrics, vec![("cpu.load".to_string(), 0.42)]);
    assert!(out.fuel_used > 0);
    println!(
        "good plugin: fuel {} elapsed {} ms uid {:?}",
        out.fuel_used, out.elapsed_ms, out.uid
    );
    #[cfg(unix)]
    if unsafe { libc::geteuid() } == 0 {
        assert_eq!(out.uid, Some(65534), "child must drop root");
    }
}

#[test]
fn infinite_loop_stops_at_fuel_limit() {
    let t = Instant::now();
    let e = run(
        &[],
        r#"(module (func (export "run") (result i32) (loop (br 0)) (i32.const 0)))"#,
    )
    .unwrap_err();
    println!("loop: {e:?} after {:?}", t.elapsed());
    assert_eq!(e, SandboxError::Limit("fuel exhausted".into()));
    assert!(t.elapsed() < Duration::from_secs(5));
}

#[test]
fn wall_clock_limit_stops_plugin_with_enough_fuel() {
    // Fuel reicht für Minuten; die Wanduhr (200 ms) greift vorher.
    let m = r#"{"name":"t","version":"1","target":"endpoint","capabilities":[],
        "limits":{"fuel":1000000000000,"memory_bytes":65536,"wall_ms":200,"output_bytes":16}}"#;
    let p = package(
        m,
        r#"(module (func (export "run") (result i32) (loop (br 0)) (i32.const 0)))"#,
        &key(),
    );
    let v = verify(&p, &trust_for(&[&p]), &policy_unlimited_fuel()).unwrap();
    let t = Instant::now();
    let e = run_isolated(&v, host(), Isolation::default()).unwrap_err();
    println!("wall: {e:?} after {:?}", t.elapsed());
    assert_eq!(e, SandboxError::Limit("wall-clock limit".into()));
    assert!(t.elapsed() < Duration::from_secs(3));
}

#[test]
fn memory_bomb_is_stopped() {
    // versucht 64 MiB zu belegen, erlaubt sind 2 MiB
    let e = run(
        &[],
        r#"(module (memory 1)
        (func (export "run") (result i32) (drop (memory.grow (i32.const 1024))) (i32.const 0)))"#,
    )
    .unwrap_err();
    println!("memory bomb: {e:?}");
    assert!(
        matches!(e, SandboxError::Limit(_) | SandboxError::Failed(_)),
        "{e:?}"
    );
}

#[test]
fn oversized_initial_memory_is_refused() {
    let e = run(
        &[],
        r#"(module (memory 1000) (func (export "run") (result i32) (i32.const 0)))"#,
    )
    .unwrap_err();
    println!("initial memory: {e:?}");
    assert!(
        matches!(e, SandboxError::Limit(_) | SandboxError::Failed(_)),
        "{e:?}"
    );
}

#[test]
fn deep_recursion_hits_stack_limit() {
    let e = run(
        &[],
        r#"(module (func $f (export "run") (result i32) (call $f)))"#,
    )
    .unwrap_err();
    println!("recursion: {e:?}");
    assert_eq!(e, SandboxError::Limit("stack overflow".into()));
}

#[test]
fn wasi_and_unknown_imports_are_refused() {
    for imp in [
        r#"(import "wasi_snapshot_preview1" "path_open" (func (param i32 i32 i32 i32 i32 i64 i64 i32 i32) (result i32)))"#,
        r#"(import "wasi_snapshot_preview1" "sock_accept" (func (param i32 i32 i32) (result i32)))"#,
        r#"(import "env" "system" (func (param i32) (result i32)))"#,
    ] {
        let e = run(
            &["log"],
            &format!(r#"(module {imp} (func (export "run") (result i32) (i32.const 0)))"#),
        )
        .unwrap_err();
        println!("import: {e:?}");
        assert!(
            matches!(e, SandboxError::Rejected(ref m) if m.starts_with("import not allowed")),
            "{e:?}"
        );
    }
}

#[test]
fn import_without_capability_is_refused() {
    let e = run(&["log"], GOOD).unwrap_err();
    assert!(
        matches!(e, SandboxError::Rejected(ref m) if m.contains("needs capability")),
        "{e:?}"
    );
}

#[test]
fn out_of_bounds_pointer_traps_without_harming_host() {
    let e = run(&["log"], r#"(module (import "daemonica" "log" (func $log (param i32 i32)))
        (memory (export "memory") 1)
        (func (export "run") (result i32) (call $log (i32.const 65530) (i32.const 100)) (i32.const 0)))"#)
        .unwrap_err();
    println!("oob: {e:?}");
    assert!(
        matches!(e, SandboxError::Failed(ref m) if m.contains("out of bounds")),
        "{e:?}"
    );
    // Host läuft weiter: nächstes Plugin funktioniert.
    run(&["log", "metrics", "device.hostname"], GOOD).expect("next plugin");
}

#[test]
fn output_flood_is_limited() {
    let e = run(&["log"], r#"(module (import "daemonica" "log" (func $log (param i32 i32)))
        (memory (export "memory") 1)
        (func (export "run") (result i32) (loop (call $log (i32.const 0) (i32.const 1000)) (br 0)) (i32.const 0)))"#)
        .unwrap_err();
    assert_eq!(e, SandboxError::Limit("output limit".into()));
}

#[test]
fn plugin_error_code_is_reported() {
    let e = run(
        &[],
        r#"(module (func (export "run") (result i32) (i32.const 3)))"#,
    )
    .unwrap_err();
    assert_eq!(e, SandboxError::Failed("plugin returned 3".into()));
    let e = run(
        &[],
        r#"(module (func (export "run") (result i32) unreachable))"#,
    )
    .unwrap_err();
    assert!(matches!(e, SandboxError::Failed(_)), "{e:?}");
}

#[test]
fn signature_approval_and_revocation() {
    let policy = HostPolicy::endpoint();
    let m = manifest(&["log"], "endpoint");
    let src = r#"(module (func (export "run") (result i32) (i32.const 0)))"#;
    let p = package(&m, src, &key());
    let t = trust_for(&[&p]);
    assert!(verify(&p, &t, &policy).is_ok());

    let rej = |r: Result<VerifiedPlugin, SandboxError>| match r {
        Err(SandboxError::Rejected(m)) => m,
        other => panic!("expected rejection, got {other:?}"),
    };

    // Code nach dem Signieren verändert
    let mut bad = p.clone();
    bad.wasm.push(0);
    assert_eq!(rej(verify(&bad, &t, &policy)), "bad signature");
    // Manifest nach dem Signieren um eine Capability erweitert
    let mut bad = p.clone();
    bad.manifest = manifest(&["log", "device.hostname"], "endpoint");
    assert_eq!(rej(verify(&bad, &t, &policy)), "bad signature");
    // fremder Schlüssel unter bekanntem Herausgebernamen
    let other = package(&m, src, &SigningKey::from_bytes(&[9u8; 32]));
    assert_eq!(rej(verify(&other, &t, &policy)), "bad signature");
    // unbekannter Herausgeber
    let mut bad = p.clone();
    bad.publisher = "someone-else".into();
    assert_eq!(rej(verify(&bad, &t, &policy)), "unknown publisher");
    // korrekt signiert, aber lokal nicht freigegeben
    let p2 = package(&manifest(&[], "endpoint"), src, &key());
    assert_eq!(
        rej(verify(&p2, &t, &policy)),
        "package not approved locally"
    );
    // freigegeben, danach gesperrt
    let mut t2 = trust_for(&[&p]);
    t2.revoked
        .insert(hex::encode(package_digest(&p.manifest, &p.wasm)));
    assert_eq!(rej(verify(&p, &t2, &policy)), "package revoked");
    // Herausgeber gesperrt
    let mut t3 = trust_for(&[&p]);
    t3.revoked_publishers.insert(PUB.into());
    assert_eq!(rej(verify(&p, &t3, &policy)), "publisher revoked");
}

#[test]
fn target_capability_and_limit_policy() {
    let policy = HostPolicy::endpoint();
    let src = r#"(module (func (export "run") (result i32) (i32.const 0)))"#;
    let check = |m: &str| {
        let p = package(m, src, &key());
        match verify(&p, &trust_for(&[&p]), &policy) {
            Err(SandboxError::Rejected(r)) => r,
            other => panic!("expected rejection, got {other:?}"),
        }
    };
    assert!(check(&manifest(&[], "server")).contains("does not match host target"));
    assert!(check(&manifest(&["net.connect"], "endpoint")).contains("capability not allowed"));
    let greedy = r#"{"name":"t","version":"1","target":"endpoint","capabilities":[],
        "limits":{"fuel":1,"memory_bytes":1073741824,"wall_ms":1,"output_bytes":1}}"#;
    assert!(check(greedy).contains("exceed host policy"));
    let extra = r#"{"name":"t","version":"1","target":"endpoint","capabilities":[],"run_as":"SYSTEM",
        "limits":{"fuel":1,"memory_bytes":1,"wall_ms":1,"output_bytes":1}}"#;
    assert!(check(extra).contains("bad manifest"));
}

#[test]
fn oversized_package_is_refused_before_parsing() {
    let mut p = package(&manifest(&[], "endpoint"), r#"(module)"#, &key());
    p.wasm = vec![0u8; MAX_WASM_BYTES + 1];
    let t = trust_for(&[]);
    assert_eq!(
        verify(&p, &t, &HostPolicy::endpoint()).unwrap_err(),
        SandboxError::Rejected("package too large".into())
    );
}

#[cfg(unix)]
#[test]
fn crashing_host_process_does_not_take_down_caller() {
    // Zu kleiner Adressraum: der Kindprozess stirbt beim Start. Der Aufrufer
    // erhält einen Fehler und läuft weiter.
    let m = manifest(&["log", "metrics", "device.hostname"], "endpoint");
    let p = package(&m, GOOD, &key());
    let v = verify(&p, &trust_for(&[&p]), &HostPolicy::endpoint()).unwrap();
    let iso = Isolation {
        address_space_bytes: 8 * 1024 * 1024,
        ..Isolation::default()
    };
    let e = run_isolated(&v, host(), iso).unwrap_err();
    println!("crashed host: {e:?}");
    assert!(matches!(e, SandboxError::Host(_)), "{e:?}");
    // und danach funktioniert es wieder
    run_isolated(&v, host(), Isolation::default()).expect("after crash");
}

#[cfg(unix)]
#[test]
fn hanging_host_process_is_killed() {
    // Prozess-Timeout kürzer als die Wanduhr des Plugins: der Aufrufer beendet
    // den Kindprozess selbst (letzte Schutzschicht, falls die Sandbox hängt).
    let m = r#"{"name":"t","version":"1","target":"endpoint","capabilities":[],
        "limits":{"fuel":1000000000000,"memory_bytes":65536,"wall_ms":2000,"output_bytes":16}}"#;
    let p = package(
        m,
        r#"(module (func (export "run") (result i32) (loop (br 0)) (i32.const 0)))"#,
        &key(),
    );
    let v = verify(&p, &trust_for(&[&p]), &policy_unlimited_fuel()).unwrap();
    let t = Instant::now();
    let iso = Isolation {
        timeout: Duration::from_millis(300),
        ..Isolation::default()
    };
    let e = run_isolated(&v, host(), iso).unwrap_err();
    assert_eq!(e, SandboxError::Limit("host process timeout".into()));
    assert!(t.elapsed() < Duration::from_secs(2));
}

#[test]
fn many_runs_measure_overhead() {
    let m = manifest(&["log", "metrics", "device.hostname"], "endpoint");
    let p = package(&m, GOOD, &key());
    let v = verify(&p, &trust_for(&[&p]), &HostPolicy::endpoint()).unwrap();
    let n = 20;
    let t = Instant::now();
    for _ in 0..n {
        run_isolated(&v, host(), Isolation::default()).unwrap();
    }
    let per = t.elapsed() / n;
    println!("isolated run incl. process start + compile: {per:?} per run");
    let t = Instant::now();
    for _ in 0..n {
        run_in_sandbox(&v.manifest, &v.wasm).unwrap();
    }
    println!(
        "in-process sandbox run incl. compile: {:?} per run",
        t.elapsed() / n
    );
}
