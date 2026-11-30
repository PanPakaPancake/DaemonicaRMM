//! PoC D: Geräteschlüssel, die die Schlüsselablage nie verlassen.
//!
//! `p256` enthält die plattformunabhängigen Adapter (rustls, rcgen) für einen
//! ECDSA-P-256-Schlüssel, der nur „signieren“ kann. Unter Windows liefert `cng`
//! einen solchen Schlüssel aus CNG (Software-KSP oder TPM über den Microsoft
//! Platform Crypto Provider). `pipe` ist die lokale Schnittstelle zwischen
//! privilegiertem Dienst und Benutzer-GUI.
//!
//! PoC-Code, kein Produktcode.

pub mod p256;

#[cfg(windows)]
pub mod cng;
#[cfg(windows)]
pub mod pipe;
