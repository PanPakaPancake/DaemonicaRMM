//! Nicht exportierbarer ECDSA-P-256-Schlüssel in Windows CNG.
//!
//! - `Provider::Platform`: Microsoft Platform Crypto Provider = TPM 2.0.
//! - `Provider::Software`: Microsoft Software Key Storage Provider (Fallback,
//!   Schlüssel liegt DPAPI-geschützt auf der Platte, ist aber nicht exportierbar).
//!
//! Der private Schlüssel verlässt die Ablage nie; signiert wird über NCryptSignHash.

use std::ptr::{null, null_mut};

use windows_sys::Win32::Security::Cryptography::{
    BCRYPT_ECCKEY_BLOB, BCRYPT_ECCPRIVATE_BLOB, BCRYPT_ECCPUBLIC_BLOB, BCRYPT_ECDSA_P256_ALGORITHM,
    MS_KEY_STORAGE_PROVIDER, MS_PLATFORM_CRYPTO_PROVIDER, NCRYPT_KEY_HANDLE,
    NCRYPT_MACHINE_KEY_FLAG, NCRYPT_PROV_HANDLE, NCRYPT_SILENT_FLAG, NCryptCreatePersistedKey,
    NCryptDeleteKey, NCryptExportKey, NCryptFinalizeKey, NCryptFreeObject, NCryptOpenKey,
    NCryptOpenStorageProvider, NCryptSignHash,
};
use windows_sys::core::{HRESULT, PCWSTR};

use crate::p256::P256Signer;

pub const NTE_BAD_KEYSET: HRESULT = 0x80090016_u32 as i32;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Provider {
    Platform,
    Software,
}

impl Provider {
    pub fn name(self) -> &'static str {
        match self {
            Provider::Platform => "Microsoft Platform Crypto Provider (TPM)",
            Provider::Software => "Microsoft Software Key Storage Provider",
        }
    }

    fn pcwstr(self) -> PCWSTR {
        match self {
            Provider::Platform => MS_PLATFORM_CRYPTO_PROVIDER,
            Provider::Software => MS_KEY_STORAGE_PROVIDER,
        }
    }
}

#[derive(Debug)]
pub struct CngError {
    pub op: &'static str,
    pub code: HRESULT,
}

impl std::fmt::Display for CngError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{} failed: 0x{:08X}", self.op, self.code as u32)
    }
}

impl std::error::Error for CngError {}

fn check(op: &'static str, code: HRESULT) -> Result<(), CngError> {
    if code == 0 {
        Ok(())
    } else {
        Err(CngError { op, code })
    }
}

fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(std::iter::once(0)).collect()
}

#[derive(Debug)]
pub struct CngKey {
    prov: NCRYPT_PROV_HANDLE,
    key: NCRYPT_KEY_HANDLE,
    pub provider: Provider,
    pub name: String,
    point: Vec<u8>,
}

// NCrypt-Handles dürfen aus mehreren Threads verwendet werden.
unsafe impl Send for CngKey {}
unsafe impl Sync for CngKey {}

impl CngKey {
    /// Öffnet den Schlüssel `name` oder legt ihn neu an. `machine`: Maschinenschlüssel
    /// (für einen Dienst als LocalSystem), sonst Benutzerschlüssel.
    /// Liefert (Schlüssel, neu_angelegt).
    pub fn open_or_create(
        provider: Provider,
        name: &str,
        machine: bool,
    ) -> Result<(CngKey, bool), CngError> {
        let flags = if machine { NCRYPT_MACHINE_KEY_FLAG } else { 0 } | NCRYPT_SILENT_FLAG;
        let wname = wide(name);
        let mut prov: NCRYPT_PROV_HANDLE = 0;
        check("NCryptOpenStorageProvider", unsafe {
            NCryptOpenStorageProvider(&mut prov, provider.pcwstr(), 0)
        })?;
        let mut key: NCRYPT_KEY_HANDLE = 0;
        let mut created = false;
        let open = unsafe { NCryptOpenKey(prov, &mut key, wname.as_ptr(), 0, flags) };
        if open == NTE_BAD_KEYSET {
            // Neu anlegen. Ohne NCRYPT_EXPORT_POLICY_PROPERTY ist der Schlüssel nicht exportierbar.
            let r = unsafe {
                NCryptCreatePersistedKey(
                    prov,
                    &mut key,
                    BCRYPT_ECDSA_P256_ALGORITHM,
                    wname.as_ptr(),
                    0,
                    flags,
                )
            };
            if let Err(e) = check("NCryptCreatePersistedKey", r) {
                unsafe { NCryptFreeObject(prov) };
                return Err(e);
            }
            if let Err(e) = check("NCryptFinalizeKey", unsafe {
                NCryptFinalizeKey(key, NCRYPT_SILENT_FLAG)
            }) {
                unsafe {
                    NCryptFreeObject(key);
                    NCryptFreeObject(prov);
                }
                return Err(e);
            }
            created = true;
        } else if let Err(e) = check("NCryptOpenKey", open) {
            unsafe { NCryptFreeObject(prov) };
            return Err(e);
        }
        let mut k = CngKey {
            prov,
            key,
            provider,
            name: name.to_string(),
            point: Vec::new(),
        };
        k.point = k.export_public()?;
        Ok((k, created))
    }

    fn export(&self, blob: PCWSTR) -> Result<Vec<u8>, CngError> {
        let mut len = 0u32;
        check("NCryptExportKey(size)", unsafe {
            NCryptExportKey(self.key, 0, blob, null(), null_mut(), 0, &mut len, 0)
        })?;
        let mut buf = vec![0u8; len as usize];
        check("NCryptExportKey", unsafe {
            NCryptExportKey(
                self.key,
                0,
                blob,
                null(),
                buf.as_mut_ptr(),
                len,
                &mut len,
                0,
            )
        })?;
        buf.truncate(len as usize);
        Ok(buf)
    }

    fn export_public(&self) -> Result<Vec<u8>, CngError> {
        let blob = self.export(BCRYPT_ECCPUBLIC_BLOB)?;
        let hdr = std::mem::size_of::<BCRYPT_ECCKEY_BLOB>();
        if blob.len() != hdr + 64 {
            return Err(CngError {
                op: "public blob length",
                code: blob.len() as i32,
            });
        }
        let mut point = vec![0x04];
        point.extend_from_slice(&blob[hdr..]);
        Ok(point)
    }

    /// Versucht, den privaten Schlüssel zu exportieren. Muss fehlschlagen.
    pub fn try_export_private(&self) -> Result<Vec<u8>, CngError> {
        self.export(BCRYPT_ECCPRIVATE_BLOB)
    }

    /// Löscht den Schlüssel dauerhaft aus der Ablage.
    pub fn delete(mut self) -> Result<(), CngError> {
        let r = unsafe { NCryptDeleteKey(self.key, 0) };
        self.key = 0; // NCryptDeleteKey gibt den Handle frei
        check("NCryptDeleteKey", r)
    }
}

impl Drop for CngKey {
    fn drop(&mut self) {
        unsafe {
            if self.key != 0 {
                NCryptFreeObject(self.key);
            }
            NCryptFreeObject(self.prov);
        }
    }
}

impl P256Signer for CngKey {
    fn public_point(&self) -> Vec<u8> {
        self.point.clone()
    }

    fn sign_p1363(&self, msg: &[u8]) -> Result<Vec<u8>, String> {
        let digest = ring::digest::digest(&ring::digest::SHA256, msg);
        let h = digest.as_ref();
        let mut sig = vec![0u8; 64];
        let mut len = 0u32;
        let r = unsafe {
            NCryptSignHash(
                self.key,
                null(),
                h.as_ptr(),
                h.len() as u32,
                sig.as_mut_ptr(),
                sig.len() as u32,
                &mut len,
                NCRYPT_SILENT_FLAG,
            )
        };
        check("NCryptSignHash", r).map_err(|e| e.to_string())?;
        sig.truncate(len as usize);
        Ok(sig)
    }
}
