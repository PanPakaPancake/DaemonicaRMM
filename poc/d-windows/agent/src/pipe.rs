//! Lokale Schnittstelle zwischen privilegiertem Dienst und Benutzer-GUI.
//!
//! - Nur lokale Clients (`PIPE_REJECT_REMOTE_CLIENTS`).
//! - Erste Instanz exklusiv (`FILE_FLAG_FIRST_PIPE_INSTANCE`): Ein anderer Prozess
//!   kann den Namen nicht vorher belegen und sich als Dienst ausgeben.
//! - Explizite DACL: SYSTEM und Administratoren Vollzugriff, interaktiv angemeldete
//!   Benutzer nur Lesen und Daten schreiben. Bewusst NICHT „GW“ (Generic Write):
//!   Das enthält bei Pipes FILE_CREATE_PIPE_INSTANCE (0x4), womit ein normaler
//!   Benutzer eine eigene Server-Instanz anlegen und sich gegenüber der GUI als
//!   Dienst ausgeben könnte (Befund im ersten Runner-Lauf).
//! - Anfragen sind auf 4 KiB begrenzt; nur fest definierte Befehle.

use std::ffi::c_void;
use std::io;
use std::ptr::null_mut;

use tokio::net::windows::named_pipe::{NamedPipeServer, ServerOptions};
use windows_sys::Win32::Foundation::{HANDLE, LocalFree};
use windows_sys::Win32::Security::Authorization::{
    ConvertSecurityDescriptorToStringSecurityDescriptorW,
    ConvertStringSecurityDescriptorToSecurityDescriptorW, GetSecurityInfo, SDDL_REVISION_1,
    SE_KERNEL_OBJECT,
};
use windows_sys::Win32::Security::{
    DACL_SECURITY_INFORMATION, PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES,
};

pub const PIPE_NAME: &str = r"\\.\pipe\daemonica-poc-agent";
/// P = geschützt (keine geerbten ACEs); SY = SYSTEM, BA = Administratoren, IU = interaktive Benutzer.
/// 0x0012008B = FILE_GENERIC_READ | FILE_WRITE_DATA (ohne FILE_CREATE_PIPE_INSTANCE).
pub const PIPE_SDDL: &str = "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x12008b;;;IU)";
pub const MAX_REQUEST: usize = 4096;

fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(std::iter::once(0)).collect()
}

/// Legt eine Pipe-Instanz mit der festen DACL an.
pub fn create_server(first: bool) -> io::Result<NamedPipeServer> {
    let sddl = wide(PIPE_SDDL);
    let mut sd: PSECURITY_DESCRIPTOR = null_mut();
    let ok = unsafe {
        ConvertStringSecurityDescriptorToSecurityDescriptorW(
            sddl.as_ptr(),
            SDDL_REVISION_1,
            &mut sd,
            null_mut(),
        )
    };
    if ok == 0 {
        return Err(io::Error::last_os_error());
    }
    let mut sa = SECURITY_ATTRIBUTES {
        nLength: std::mem::size_of::<SECURITY_ATTRIBUTES>() as u32,
        lpSecurityDescriptor: sd,
        bInheritHandle: 0,
    };
    let r = unsafe {
        ServerOptions::new()
            .first_pipe_instance(first)
            .reject_remote_clients(true)
            .max_instances(8)
            .create_with_security_attributes_raw(PIPE_NAME, &mut sa as *mut _ as *mut c_void)
    };
    unsafe { LocalFree(sd) };
    r
}

/// Liest die DACL eines Kernel-Objekts (z. B. der Pipe) als SDDL.
pub fn dacl_sddl(obj: &impl std::os::windows::io::AsRawHandle) -> io::Result<String> {
    let handle = obj.as_raw_handle() as HANDLE;
    let mut sd: PSECURITY_DESCRIPTOR = null_mut();
    let r = unsafe {
        GetSecurityInfo(
            handle,
            SE_KERNEL_OBJECT,
            DACL_SECURITY_INFORMATION,
            null_mut(),
            null_mut(),
            null_mut(),
            null_mut(),
            &mut sd,
        )
    };
    if r != 0 {
        return Err(io::Error::from_raw_os_error(r as i32));
    }
    let mut s: *mut u16 = null_mut();
    let mut len = 0u32;
    let ok = unsafe {
        ConvertSecurityDescriptorToStringSecurityDescriptorW(
            sd,
            SDDL_REVISION_1,
            DACL_SECURITY_INFORMATION,
            &mut s,
            &mut len,
        )
    };
    unsafe { LocalFree(sd) };
    if ok == 0 {
        return Err(io::Error::last_os_error());
    }
    let out = String::from_utf16_lossy(unsafe { std::slice::from_raw_parts(s, len as usize) })
        .trim_end_matches('\0')
        .to_string();
    unsafe { LocalFree(s as *mut c_void) };
    Ok(out)
}
