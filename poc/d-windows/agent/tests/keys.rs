//! Signier-Adapter gegen echte TLS-1.3-Handshakes mit Client-Zertifikat.
//! Läuft überall mit dem Software-Referenzschlüssel; unter Windows zusätzlich
//! mit einem nicht exportierbaren CNG-Schlüssel (und mit TPM, falls vorhanden).

use std::sync::Arc;

use daemonica_poc_winsvc::p256::{P256Signer, RcgenKey, SoftwareKey, certified_key};
use rcgen::{
    BasicConstraints, CertificateParams, CertificateSigningRequestParams, CertifiedIssuer, IsCa,
    KeyPair,
};
use rustls::pki_types::{CertificateDer, PrivateKeyDer, PrivatePkcs8KeyDer, ServerName};
use rustls::server::WebPkiClientVerifier;
use rustls::sign::SingleCertAndKey;
use rustls::{ClientConfig, ClientConnection, RootCertStore, ServerConfig, ServerConnection};

struct Pki {
    ca: CertifiedIssuer<'static, KeyPair>,
    server_cert: CertificateDer<'static>,
    server_key: PrivateKeyDer<'static>,
}

fn pki() -> Pki {
    let mut p = CertificateParams::new(Vec::<String>::new()).unwrap();
    p.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    let ca = CertifiedIssuer::self_signed(p, KeyPair::generate().unwrap()).unwrap();
    let sk = KeyPair::generate().unwrap();
    let server_cert = CertificateParams::new(vec!["localhost".to_string()])
        .unwrap()
        .signed_by(&sk, &ca)
        .unwrap();
    Pki {
        server_cert: server_cert.der().clone(),
        server_key: PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(sk.serialize_der())),
        ca,
    }
}

/// Gerätezertifikat über einen CSR, den der externe Schlüssel signiert (wie beim Enrollment).
fn device_cert<S: P256Signer>(pki: &Pki, key: &S) -> CertificateDer<'static> {
    let csr = CertificateParams::new(Vec::<String>::new())
        .unwrap()
        .serialize_request(&RcgenKey::new(key))
        .unwrap();
    // from_der prüft die CSR-Signatur.
    let parsed =
        CertificateSigningRequestParams::from_der(csr.der()).expect("CSR signature must verify");
    parsed.signed_by(&pki.ca).unwrap().der().clone()
}

/// Führt einen TLS-1.3-Handshake im Speicher durch. Ok(peer cert) oder Fehler.
fn handshake<S: P256Signer + 'static>(
    pki: &Pki,
    cert: CertificateDer<'static>,
    key: Arc<S>,
) -> Result<CertificateDer<'static>, rustls::Error> {
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    let mut roots = RootCertStore::empty();
    roots.add(pki.ca.der().clone()).unwrap();
    let roots = Arc::new(roots);

    let verifier = WebPkiClientVerifier::builder_with_provider(roots.clone(), provider.clone())
        .build()
        .unwrap();
    let scfg = ServerConfig::builder_with_provider(provider.clone())
        .with_protocol_versions(&[&rustls::version::TLS13])
        .unwrap()
        .with_client_cert_verifier(verifier)
        .with_single_cert(vec![pki.server_cert.clone()], pki.server_key.clone_key())
        .unwrap();
    let ccfg = ClientConfig::builder_with_provider(provider)
        .with_protocol_versions(&[&rustls::version::TLS13])
        .unwrap()
        .with_root_certificates(roots)
        .with_client_cert_resolver(Arc::new(SingleCertAndKey::from(certified_key(cert, key))));

    let mut client =
        ClientConnection::new(Arc::new(ccfg), ServerName::try_from("localhost").unwrap()).unwrap();
    let mut server = ServerConnection::new(Arc::new(scfg)).unwrap();
    for _ in 0..20 {
        let mut buf = Vec::new();
        while client.wants_write() {
            client.write_tls(&mut buf).unwrap();
        }
        let mut rd = &buf[..];
        while !rd.is_empty() {
            server.read_tls(&mut rd).unwrap();
            server.process_new_packets()?;
        }
        let mut buf = Vec::new();
        while server.wants_write() {
            server.write_tls(&mut buf).unwrap();
        }
        let mut rd = &buf[..];
        while !rd.is_empty() {
            client.read_tls(&mut rd).unwrap();
            client.process_new_packets()?;
        }
        if !client.is_handshaking() && !server.is_handshaking() {
            return Ok(server.peer_certificates().expect("client cert")[0].clone());
        }
    }
    Err(rustls::Error::General("handshake did not complete".into()))
}

fn check_key<S: P256Signer + 'static>(key: Arc<S>) {
    let pki = pki();
    let cert = device_cert(&pki, key.as_ref());
    let peer =
        handshake(&pki, cert.clone(), key.clone()).expect("mTLS handshake with external key");
    assert_eq!(peer, cert);

    // Negativ: Zertifikat passt nicht zum Schlüssel -> Server lehnt ab.
    let other = SoftwareKey::generate();
    let wrong = device_cert(&pki, &other);
    assert!(
        handshake(&pki, wrong, key).is_err(),
        "handshake must fail when cert and key do not match"
    );
}

#[test]
fn software_reference_key_works_for_csr_and_mtls() {
    check_key(Arc::new(SoftwareKey::generate()));
}

#[cfg(windows)]
mod windows {
    use super::*;
    use daemonica_poc_winsvc::cng::{CngKey, Provider};

    fn name(tag: &str) -> String {
        format!("DaemonicaRMM-PoC-Test-{tag}-{}", std::process::id())
    }

    #[test]
    fn cng_software_key_is_not_exportable_and_works_for_mtls() {
        let n = name("sw");
        let (key, created) = CngKey::open_or_create(Provider::Software, &n, false).unwrap();
        assert!(created);
        let err = key
            .try_export_private()
            .expect_err("private key export must be refused");
        println!("software KSP private export refused: {err}");
        let key = Arc::new(key);
        check_key(key.clone());

        // Persistenz: erneutes Öffnen liefert denselben Schlüssel.
        let (again, created) = CngKey::open_or_create(Provider::Software, &n, false).unwrap();
        assert!(!created);
        assert_eq!(again.public_point(), key.public_point());
        again.delete().unwrap();
    }

    /// Ergebnis hängt von der Hardware ab; der Test protokolliert es und schlägt nur
    /// fehl, wenn ein TPM-Schlüssel exportierbar wäre oder mTLS damit nicht funktioniert.
    #[test]
    fn tpm_key_if_available() {
        let n = name("tpm");
        match CngKey::open_or_create(Provider::Platform, &n, false) {
            Ok((key, _)) => {
                println!("TPM available");
                assert!(
                    key.try_export_private().is_err(),
                    "TPM key must not be exportable"
                );
                let key = Arc::new(key);
                check_key(key.clone());
                Arc::try_unwrap(key).unwrap().delete().unwrap();
            }
            Err(e) => println!("TPM not available on this machine: {e}"),
        }
    }
}
