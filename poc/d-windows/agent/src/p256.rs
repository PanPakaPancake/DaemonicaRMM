//! Adapter für einen ECDSA-P-256-Schlüssel, dessen privater Teil nicht im
//! Prozess liegt (R-022): rustls (TLS-Client-Authentisierung) und rcgen (CSR).

use std::fmt::Debug;
use std::sync::Arc;

use rustls::pki_types::CertificateDer;
use rustls::sign::{CertifiedKey, Signer, SigningKey};
use rustls::{SignatureAlgorithm, SignatureScheme};

/// Ein Schlüssel, der nur signieren kann.
pub trait P256Signer: Debug + Send + Sync {
    /// Öffentlicher Punkt, unkomprimiert: 0x04 || X || Y (65 Byte).
    fn public_point(&self) -> Vec<u8>;
    /// ECDSA-P-256 mit SHA-256 über `msg`; Ergebnis r || s (je 32 Byte, IEEE P1363).
    fn sign_p1363(&self, msg: &[u8]) -> Result<Vec<u8>, String>;
}

/// r || s (P1363) -> DER `SEQUENCE { INTEGER r, INTEGER s }`, wie TLS und X.509 es erwarten.
pub fn p1363_to_der(sig: &[u8]) -> Result<Vec<u8>, String> {
    if sig.len() != 64 {
        return Err(format!("unexpected signature length {}", sig.len()));
    }
    fn int(v: &[u8]) -> Vec<u8> {
        let mut v = v;
        while v.len() > 1 && v[0] == 0 {
            v = &v[1..];
        }
        let mut out = vec![0x02];
        if v[0] & 0x80 != 0 {
            out.push(v.len() as u8 + 1);
            out.push(0);
        } else {
            out.push(v.len() as u8);
        }
        out.extend_from_slice(v);
        out
    }
    let (r, s) = (int(&sig[..32]), int(&sig[32..]));
    let mut out = vec![0x30, (r.len() + s.len()) as u8];
    out.extend(r);
    out.extend(s);
    Ok(out)
}

// ---------------------------------------------------------------- rustls

#[derive(Debug)]
pub struct TlsKey<S: P256Signer>(pub Arc<S>);

#[derive(Debug)]
struct TlsSigner<S: P256Signer>(Arc<S>);

impl<S: P256Signer + 'static> SigningKey for TlsKey<S> {
    fn choose_scheme(&self, offered: &[SignatureScheme]) -> Option<Box<dyn Signer>> {
        offered
            .contains(&SignatureScheme::ECDSA_NISTP256_SHA256)
            .then(|| Box::new(TlsSigner(self.0.clone())) as Box<dyn Signer>)
    }

    fn algorithm(&self) -> SignatureAlgorithm {
        SignatureAlgorithm::ECDSA
    }
}

impl<S: P256Signer + 'static> Signer for TlsSigner<S> {
    fn sign(&self, message: &[u8]) -> Result<Vec<u8>, rustls::Error> {
        let raw = self.0.sign_p1363(message).map_err(rustls::Error::General)?;
        p1363_to_der(&raw).map_err(rustls::Error::General)
    }

    fn scheme(&self) -> SignatureScheme {
        SignatureScheme::ECDSA_NISTP256_SHA256
    }
}

/// Zertifikat + externer Schlüssel für `ClientConfig::with_client_cert_resolver`.
pub fn certified_key<S: P256Signer + 'static>(
    cert: CertificateDer<'static>,
    key: Arc<S>,
) -> CertifiedKey {
    CertifiedKey::new(vec![cert], Arc::new(TlsKey(key)))
}

// ---------------------------------------------------------------- rcgen (CSR)

pub struct RcgenKey<'a, S: P256Signer> {
    key: &'a S,
    point: Vec<u8>,
}

impl<'a, S: P256Signer> RcgenKey<'a, S> {
    pub fn new(key: &'a S) -> Self {
        RcgenKey {
            point: key.public_point(),
            key,
        }
    }
}

impl<S: P256Signer> rcgen::PublicKeyData for RcgenKey<'_, S> {
    fn der_bytes(&self) -> &[u8] {
        &self.point
    }

    fn algorithm(&self) -> &'static rcgen::SignatureAlgorithm {
        &rcgen::PKCS_ECDSA_P256_SHA256
    }
}

impl<S: P256Signer> rcgen::SigningKey for RcgenKey<'_, S> {
    fn sign(&self, msg: &[u8]) -> Result<Vec<u8>, rcgen::Error> {
        let raw = self
            .key
            .sign_p1363(msg)
            .map_err(|_| rcgen::Error::RemoteKeyError)?;
        p1363_to_der(&raw).map_err(|_| rcgen::Error::RemoteKeyError)
    }
}

// ---------------------------------------------------------------- Software-Referenz

/// Referenzimplementierung mit ring (nur Tests und Nicht-Windows-Plattformen).
/// Bildet bewusst dieselbe Schnittstelle wie der CNG-Schlüssel nach.
#[derive(Debug)]
pub struct SoftwareKey {
    pair: ring::signature::EcdsaKeyPair,
    rng: ring::rand::SystemRandom,
}

impl SoftwareKey {
    pub fn generate() -> Self {
        use ring::signature::{ECDSA_P256_SHA256_FIXED_SIGNING, EcdsaKeyPair};
        let rng = ring::rand::SystemRandom::new();
        let pkcs8 =
            EcdsaKeyPair::generate_pkcs8(&ECDSA_P256_SHA256_FIXED_SIGNING, &rng).expect("keygen");
        let pair = EcdsaKeyPair::from_pkcs8(&ECDSA_P256_SHA256_FIXED_SIGNING, pkcs8.as_ref(), &rng)
            .expect("pkcs8");
        SoftwareKey { pair, rng }
    }
}

impl P256Signer for SoftwareKey {
    fn public_point(&self) -> Vec<u8> {
        use ring::signature::KeyPair;
        self.pair.public_key().as_ref().to_vec()
    }

    fn sign_p1363(&self, msg: &[u8]) -> Result<Vec<u8>, String> {
        self.pair
            .sign(&self.rng, msg)
            .map(|s| s.as_ref().to_vec())
            .map_err(|_| "sign failed".to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn der_encoding_handles_leading_zero_and_high_bit() {
        let mut sig = [0u8; 64];
        sig[0] = 0x80; // r: Hochbit gesetzt -> 0x00 voranstellen
        sig[63] = 0x01; // s: führende Nullen entfernen
        let der = p1363_to_der(&sig).unwrap();
        assert_eq!(&der[..4], &[0x30, 38, 0x02, 33]);
        assert_eq!(der[4], 0x00);
        assert_eq!(&der[der.len() - 3..], &[0x02, 0x01, 0x01]);
        assert!(p1363_to_der(&[0u8; 63]).is_err());
    }
}
