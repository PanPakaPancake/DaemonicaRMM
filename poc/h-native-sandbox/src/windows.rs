//! Windows: Plugin im Less Privileged AppContainer (LPAC) und Job Object starten.
//!
//! Ablauf:
//! 1. AppContainer-Profil anlegen (oder vorhandenes nutzen), SID ermitteln.
//! 2. Dem Plugin-Verzeichnis eine Lese-/Ausführen-Freigabe für genau diese SID geben.
//!    Alles andere (Benutzerprofil, Temp, andere Plugins) bleibt unzugänglich.
//! 3. Job Object mit Grenzen anlegen.
//! 4. Prozess mit Attributliste starten: AppContainer ohne Capabilities, LPAC,
//!    Mitigations, keine Kindprozesse, Handle-Liste (nur die drei Pipes), Job-Liste
//!    (der Prozess ist vom ersten Befehl an im Job).
//! 5. Ein- und Ausgabe über anonyme Pipes, Wanduhr, Ausgabegrenze.

use crate::{Exit, KillReason, Layer, RunOutput, SandboxConfig, capture, feed};
use std::ffi::{OsStr, c_void};
use std::fs::File;
use std::os::windows::ffi::OsStrExt;
use std::os::windows::io::FromRawHandle;
use std::path::Path;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;
use windows_sys::Win32::Foundation::{
    CloseHandle, ERROR_SUCCESS, HANDLE, HANDLE_FLAG_INHERIT, LocalFree, SetHandleInformation,
    WAIT_OBJECT_0,
};
use windows_sys::Win32::Security::Authorization::{
    EXPLICIT_ACCESS_W, GRANT_ACCESS, GetNamedSecurityInfoW, SE_FILE_OBJECT, SetEntriesInAclW,
    SetNamedSecurityInfoW, TRUSTEE_IS_SID, TRUSTEE_IS_UNKNOWN, TRUSTEE_W,
};
use windows_sys::Win32::Security::Isolation::{
    CreateAppContainerProfile, DeleteAppContainerProfile, DeriveAppContainerSidFromAppContainerName,
};
use windows_sys::Win32::Security::{
    ACL, DACL_SECURITY_INFORMATION, FreeSid, PSECURITY_DESCRIPTOR, PSID, SECURITY_ATTRIBUTES,
    SECURITY_CAPABILITIES, SUB_CONTAINERS_AND_OBJECTS_INHERIT,
};
use windows_sys::Win32::System::JobObjects::{
    CreateJobObjectW, JOB_OBJECT_CPU_RATE_CONTROL_ENABLE, JOB_OBJECT_CPU_RATE_CONTROL_HARD_CAP,
    JOB_OBJECT_LIMIT_ACTIVE_PROCESS, JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION,
    JOB_OBJECT_LIMIT_JOB_MEMORY, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    JOB_OBJECT_LIMIT_PROCESS_MEMORY, JOB_OBJECT_LIMIT_PROCESS_TIME,
    JOBOBJECT_BASIC_UI_RESTRICTIONS, JOBOBJECT_CPU_RATE_CONTROL_INFORMATION,
    JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectBasicUIRestrictions,
    JobObjectCpuRateControlInformation, JobObjectExtendedLimitInformation,
    QueryInformationJobObject, SetInformationJobObject, TerminateJobObject,
};
use windows_sys::Win32::System::Pipes::CreatePipe;
use windows_sys::Win32::System::Threading::{
    CREATE_UNICODE_ENVIRONMENT, CreateProcessW, DETACHED_PROCESS, DeleteProcThreadAttributeList,
    EXTENDED_STARTUPINFO_PRESENT, GetExitCodeProcess, InitializeProcThreadAttributeList,
    LPPROC_THREAD_ATTRIBUTE_LIST, PROC_THREAD_ATTRIBUTE_ALL_APPLICATION_PACKAGES_POLICY,
    PROC_THREAD_ATTRIBUTE_CHILD_PROCESS_POLICY, PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
    PROC_THREAD_ATTRIBUTE_JOB_LIST, PROC_THREAD_ATTRIBUTE_MITIGATION_POLICY,
    PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES, PROCESS_INFORMATION, STARTF_USESTDHANDLES,
    STARTUPINFOEXW, UpdateProcThreadAttribute, WaitForSingleObject,
};

// Werte aus winnt.h (in windows-sys nicht enthalten).
const MP_DEP_ENABLE: u64 = 0x01;
const MP_SEHOP_ENABLE: u64 = 0x04;
const MP_HEAP_TERMINATE_ALWAYS_ON: u64 = 1 << 12;
const MP_BOTTOM_UP_ASLR_ALWAYS_ON: u64 = 1 << 16;
const MP_HIGH_ENTROPY_ASLR_ALWAYS_ON: u64 = 1 << 20;
const MP_STRICT_HANDLE_CHECKS_ALWAYS_ON: u64 = 1 << 24;
const MP_WIN32K_SYSTEM_CALL_DISABLE_ALWAYS_ON: u64 = 1 << 28;
const MP_EXTENSION_POINT_DISABLE_ALWAYS_ON: u64 = 1 << 32;
const MP_PROHIBIT_DYNAMIC_CODE_ALWAYS_ON: u64 = 1 << 36;
const MP_FONT_DISABLE_ALWAYS_ON: u64 = 1 << 48;
const MP_IMAGE_LOAD_NO_REMOTE_ALWAYS_ON: u64 = 1 << 52;
const MP_IMAGE_LOAD_NO_LOW_LABEL_ALWAYS_ON: u64 = 1 << 56;
const MP_IMAGE_LOAD_PREFER_SYSTEM32_ALWAYS_ON: u64 = 1 << 60;

const PROCESS_CREATION_CHILD_PROCESS_RESTRICTED: u32 = 0x01;
const PROCESS_CREATION_ALL_APPLICATION_PACKAGES_OPT_OUT: u32 = 0x01;
const GENERIC_READ: u32 = 0x8000_0000;
const GENERIC_EXECUTE: u32 = 0x2000_0000;
const HRESULT_ALREADY_EXISTS: i32 = 0x800700B7u32 as i32;

pub fn mitigation_flags() -> u64 {
    MP_DEP_ENABLE
        | MP_SEHOP_ENABLE
        | MP_HEAP_TERMINATE_ALWAYS_ON
        | MP_BOTTOM_UP_ASLR_ALWAYS_ON
        | MP_HIGH_ENTROPY_ASLR_ALWAYS_ON
        | MP_STRICT_HANDLE_CHECKS_ALWAYS_ON
        | MP_WIN32K_SYSTEM_CALL_DISABLE_ALWAYS_ON
        | MP_EXTENSION_POINT_DISABLE_ALWAYS_ON
        | MP_PROHIBIT_DYNAMIC_CODE_ALWAYS_ON
        | MP_FONT_DISABLE_ALWAYS_ON
        | MP_IMAGE_LOAD_NO_REMOTE_ALWAYS_ON
        | MP_IMAGE_LOAD_NO_LOW_LABEL_ALWAYS_ON
        | MP_IMAGE_LOAD_PREFER_SYSTEM32_ALWAYS_ON
}

fn wide(s: &OsStr) -> Vec<u16> {
    s.encode_wide().chain(std::iter::once(0)).collect()
}

fn last_err(what: &str) -> std::io::Error {
    let e = std::io::Error::last_os_error();
    std::io::Error::new(e.kind(), format!("{what}: {e}"))
}

/// Schließt ein HANDLE beim Verlassen des Gültigkeitsbereichs.
struct Owned(HANDLE);
impl Drop for Owned {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe { CloseHandle(self.0) };
        }
    }
}

/// AppContainer-SID; wird mit FreeSid freigegeben.
pub struct ContainerSid(PSID);
impl Drop for ContainerSid {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe { FreeSid(self.0) };
        }
    }
}

/// Legt das AppContainer-Profil an oder liefert die SID des vorhandenen.
pub fn ensure_container(name: &str) -> std::io::Result<ContainerSid> {
    let n = wide(OsStr::new(name));
    let mut sid: PSID = std::ptr::null_mut();
    let hr = unsafe {
        CreateAppContainerProfile(
            n.as_ptr(),
            n.as_ptr(),
            n.as_ptr(),
            std::ptr::null(),
            0,
            &mut sid,
        )
    };
    if hr == HRESULT_ALREADY_EXISTS {
        let hr = unsafe { DeriveAppContainerSidFromAppContainerName(n.as_ptr(), &mut sid) };
        if hr != 0 {
            return Err(std::io::Error::other(format!(
                "DeriveAppContainerSid: 0x{hr:08x}"
            )));
        }
    } else if hr != 0 {
        return Err(std::io::Error::other(format!(
            "CreateAppContainerProfile: 0x{hr:08x}"
        )));
    }
    Ok(ContainerSid(sid))
}

pub fn delete_container(name: &str) {
    let n = wide(OsStr::new(name));
    unsafe { DeleteAppContainerProfile(n.as_ptr()) };
}

/// Ergänzt die DACL von `path` um Lesen/Ausführen für `sid` (vererbt auf Inhalt).
pub fn grant_read_execute(path: &Path, sid: &ContainerSid) -> std::io::Result<()> {
    grant_read_execute_raw(path, sid.0)
}

/// Wie `grant_read_execute`, aber für eine SID in Textform (z. B. `S-1-15-2-1` =
/// ALL APPLICATION PACKAGES). Nur für Tests.
pub fn grant_read_execute_sid_string(path: &Path, sid: &str) -> std::io::Result<()> {
    use windows_sys::Win32::Security::Authorization::ConvertStringSidToSidW;
    let w = wide(OsStr::new(sid));
    let mut psid: PSID = std::ptr::null_mut();
    if unsafe { ConvertStringSidToSidW(w.as_ptr(), &mut psid) } == 0 {
        return Err(last_err("ConvertStringSidToSidW"));
    }
    let r = grant_read_execute_raw(path, psid);
    unsafe { LocalFree(psid as _) };
    r
}

fn grant_read_execute_raw(path: &Path, sid: PSID) -> std::io::Result<()> {
    let p = wide(path.as_os_str());
    unsafe {
        let mut old: *mut ACL = std::ptr::null_mut();
        let mut sd: PSECURITY_DESCRIPTOR = std::ptr::null_mut();
        let rc = GetNamedSecurityInfoW(
            p.as_ptr(),
            SE_FILE_OBJECT,
            DACL_SECURITY_INFORMATION,
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            &mut old,
            std::ptr::null_mut(),
            &mut sd,
        );
        if rc != ERROR_SUCCESS {
            return Err(std::io::Error::from_raw_os_error(rc as i32));
        }
        let ea = EXPLICIT_ACCESS_W {
            grfAccessPermissions: GENERIC_READ | GENERIC_EXECUTE,
            grfAccessMode: GRANT_ACCESS,
            grfInheritance: SUB_CONTAINERS_AND_OBJECTS_INHERIT,
            Trustee: TRUSTEE_W {
                pMultipleTrustee: std::ptr::null_mut(),
                MultipleTrusteeOperation: 0,
                TrusteeForm: TRUSTEE_IS_SID,
                TrusteeType: TRUSTEE_IS_UNKNOWN,
                ptstrName: sid as *mut u16,
            },
        };
        let mut new: *mut ACL = std::ptr::null_mut();
        let rc = SetEntriesInAclW(1, &ea, old, &mut new);
        LocalFree(sd as _);
        if rc != ERROR_SUCCESS {
            return Err(std::io::Error::from_raw_os_error(rc as i32));
        }
        let rc = SetNamedSecurityInfoW(
            p.as_ptr(),
            SE_FILE_OBJECT,
            DACL_SECURITY_INFORMATION,
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            new,
            std::ptr::null(),
        );
        LocalFree(new as _);
        if rc != ERROR_SUCCESS {
            return Err(std::io::Error::from_raw_os_error(rc as i32));
        }
    }
    Ok(())
}

fn create_job(cfg: &SandboxConfig) -> std::io::Result<Owned> {
    let job = unsafe { CreateJobObjectW(std::ptr::null(), std::ptr::null()) };
    if job.is_null() {
        return Err(last_err("CreateJobObjectW"));
    }
    let job = Owned(job);
    let l = &cfg.limits;
    let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = unsafe { std::mem::zeroed() };
    // Grundsätzlich: Prozess stirbt mit dem Job-Handle (also auch, wenn der Agent abstürzt),
    // und unbehandelte Ausnahmen erzeugen keinen Fehlerdialog.
    let mut flags =
        JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION;
    if cfg.is_on(Layer::JobObject) {
        flags |= JOB_OBJECT_LIMIT_ACTIVE_PROCESS
            | JOB_OBJECT_LIMIT_PROCESS_MEMORY
            | JOB_OBJECT_LIMIT_JOB_MEMORY
            | JOB_OBJECT_LIMIT_PROCESS_TIME;
        info.BasicLimitInformation.ActiveProcessLimit = 1;
        // Einheit: 100 ns
        info.BasicLimitInformation.PerProcessUserTimeLimit = (l.cpu_seconds as i64) * 10_000_000;
        info.ProcessMemoryLimit = l.memory_bytes as usize;
        info.JobMemoryLimit = l.memory_bytes as usize;
    }
    info.BasicLimitInformation.LimitFlags = flags;
    let ok = unsafe {
        SetInformationJobObject(
            job.0,
            JobObjectExtendedLimitInformation,
            &info as *const _ as *const c_void,
            std::mem::size_of_val(&info) as u32,
        )
    };
    if ok == 0 {
        return Err(last_err("JobObjectExtendedLimitInformation"));
    }
    if cfg.is_on(Layer::JobObject) {
        // Keine Zwischenablage, keine globalen Atome, keine Systemeinstellungen,
        // kein Abmelden/Herunterfahren, keine fremden Fensterhandles, kein Desktopwechsel.
        let ui = JOBOBJECT_BASIC_UI_RESTRICTIONS {
            UIRestrictionsClass: 0xFF,
        };
        let ok = unsafe {
            SetInformationJobObject(
                job.0,
                JobObjectBasicUIRestrictions,
                &ui as *const _ as *const c_void,
                std::mem::size_of_val(&ui) as u32,
            )
        };
        if ok == 0 {
            return Err(last_err("JobObjectBasicUIRestrictions"));
        }
        let mut cpu: JOBOBJECT_CPU_RATE_CONTROL_INFORMATION = unsafe { std::mem::zeroed() };
        cpu.ControlFlags =
            JOB_OBJECT_CPU_RATE_CONTROL_ENABLE | JOB_OBJECT_CPU_RATE_CONTROL_HARD_CAP;
        // Einheit: 1/100 Prozent der gesamten Rechenleistung
        cpu.Anonymous.CpuRate = l.cpu_rate_percent.clamp(1, 100) * 100;
        let ok = unsafe {
            SetInformationJobObject(
                job.0,
                JobObjectCpuRateControlInformation,
                &cpu as *const _ as *const c_void,
                std::mem::size_of_val(&cpu) as u32,
            )
        };
        if ok == 0 {
            return Err(last_err("JobObjectCpuRateControlInformation"));
        }
    }
    Ok(job)
}

/// Anonyme Pipe; `child_reads` bestimmt, welches Ende der Kindprozess erbt.
fn pipe(child_reads: bool) -> std::io::Result<(Owned, Owned)> {
    let sa = SECURITY_ATTRIBUTES {
        nLength: std::mem::size_of::<SECURITY_ATTRIBUTES>() as u32,
        lpSecurityDescriptor: std::ptr::null_mut(),
        bInheritHandle: 1,
    };
    let mut r: HANDLE = std::ptr::null_mut();
    let mut w: HANDLE = std::ptr::null_mut();
    if unsafe { CreatePipe(&mut r, &mut w, &sa, 0) } == 0 {
        return Err(last_err("CreatePipe"));
    }
    let (r, w) = (Owned(r), Owned(w));
    // Das Ende des Agents darf nicht vererbt werden.
    let parent = if child_reads { &w } else { &r };
    if unsafe { SetHandleInformation(parent.0, HANDLE_FLAG_INHERIT, 0) } == 0 {
        return Err(last_err("SetHandleInformation"));
    }
    // (Kind-Ende, Agent-Ende)
    Ok(if child_reads { (r, w) } else { (w, r) })
}

struct AttrList {
    buf: Vec<u8>,
}
impl AttrList {
    fn new(count: u32) -> std::io::Result<Self> {
        let mut size = 0usize;
        unsafe { InitializeProcThreadAttributeList(std::ptr::null_mut(), count, 0, &mut size) };
        let mut buf = vec![0u8; size];
        if unsafe {
            InitializeProcThreadAttributeList(
                buf.as_mut_ptr() as LPPROC_THREAD_ATTRIBUTE_LIST,
                count,
                0,
                &mut size,
            )
        } == 0
        {
            return Err(last_err("InitializeProcThreadAttributeList"));
        }
        Ok(Self { buf })
    }
    fn ptr(&mut self) -> LPPROC_THREAD_ATTRIBUTE_LIST {
        self.buf.as_mut_ptr() as LPPROC_THREAD_ATTRIBUTE_LIST
    }
    /// `value` muss bis CreateProcessW gültig bleiben.
    fn set(&mut self, attr: u32, value: *const c_void, size: usize) -> std::io::Result<()> {
        let ok = unsafe {
            UpdateProcThreadAttribute(
                self.ptr(),
                0,
                attr as usize,
                value,
                size,
                std::ptr::null_mut(),
                std::ptr::null(),
            )
        };
        if ok == 0 {
            return Err(last_err(&format!("UpdateProcThreadAttribute 0x{attr:x}")));
        }
        Ok(())
    }
}
impl Drop for AttrList {
    fn drop(&mut self) {
        unsafe { DeleteProcThreadAttributeList(self.ptr()) };
    }
}

pub fn run(cfg: &SandboxConfig, input: &[u8]) -> std::io::Result<RunOutput> {
    let start = Instant::now();
    let sid = if cfg.is_on(Layer::AppContainer) {
        let sid = ensure_container(&cfg.container_name)?;
        grant_read_execute(&cfg.plugin_dir, &sid)?;
        Some(sid)
    } else {
        None
    };
    let job = create_job(cfg)?;

    let (in_child, in_parent) = pipe(true)?;
    let (out_child, out_parent) = pipe(false)?;
    let (err_child, err_parent) = pipe(false)?;

    // Alle Werte für die Attributliste müssen bis CreateProcessW leben.
    let mut caps = SECURITY_CAPABILITIES {
        AppContainerSid: std::ptr::null_mut(),
        Capabilities: std::ptr::null_mut(), // keine Capabilities: kein Netz, keine Bibliotheken
        CapabilityCount: 0,
        Reserved: 0,
    };
    let lpac: u32 = PROCESS_CREATION_ALL_APPLICATION_PACKAGES_OPT_OUT;
    let mitigations: u64 = std::env::var("DAEMONICA_DIAG_MITIGATIONS")
        .ok()
        .and_then(|v| u64::from_str_radix(&v, 16).ok())
        .unwrap_or_else(mitigation_flags);
    let child_policy: u32 = PROCESS_CREATION_CHILD_PROCESS_RESTRICTED;
    let handles: [HANDLE; 3] = [in_child.0, out_child.0, err_child.0];
    let jobs: [HANDLE; 1] = [job.0];

    let mut attrs = AttrList::new(6)?;
    if let Some(sid) = &sid {
        caps.AppContainerSid = sid.0;
        attrs.set(
            PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES,
            &caps as *const _ as *const c_void,
            std::mem::size_of_val(&caps),
        )?;
        if cfg.is_on(Layer::Lpac) {
            attrs.set(
                PROC_THREAD_ATTRIBUTE_ALL_APPLICATION_PACKAGES_POLICY,
                &lpac as *const _ as *const c_void,
                std::mem::size_of_val(&lpac),
            )?;
        }
    }
    if cfg.is_on(Layer::Mitigations) {
        attrs.set(
            PROC_THREAD_ATTRIBUTE_MITIGATION_POLICY,
            &mitigations as *const _ as *const c_void,
            std::mem::size_of_val(&mitigations),
        )?;
    }
    if cfg.is_on(Layer::ChildProcessPolicy) {
        attrs.set(
            PROC_THREAD_ATTRIBUTE_CHILD_PROCESS_POLICY,
            &child_policy as *const _ as *const c_void,
            std::mem::size_of_val(&child_policy),
        )?;
    }
    let diag = |k: &str| std::env::var_os(k).is_some();
    if !diag("DAEMONICA_DIAG_NO_HANDLELIST") {
        attrs.set(
            PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
            handles.as_ptr() as *const c_void,
            std::mem::size_of_val(&handles),
        )?;
    }
    if !diag("DAEMONICA_DIAG_NO_JOBLIST") {
        attrs.set(
            PROC_THREAD_ATTRIBUTE_JOB_LIST,
            jobs.as_ptr() as *const c_void,
            std::mem::size_of_val(&jobs),
        )?;
    }

    let mut si: STARTUPINFOEXW = unsafe { std::mem::zeroed() };
    si.StartupInfo.cb = std::mem::size_of::<STARTUPINFOEXW>() as u32;
    si.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
    si.StartupInfo.hStdInput = in_child.0;
    si.StartupInfo.hStdOutput = out_child.0;
    si.StartupInfo.hStdError = err_child.0;
    si.lpAttributeList = attrs.ptr();

    // Minimale Umgebung: nur SystemRoot (wird von Systembibliotheken gebraucht).
    // Windows biegt TEMP/TMP/LOCALAPPDATA beim Start in den AppContainer-Ordner um und
    // braucht sie dafür im Block (sonst ERROR_ENVVAR_NOT_FOUND).
    let keys: Vec<String> = match std::env::var("DAEMONICA_DIAG_ENV_KEYS") {
        Ok(v) => v.split(',').map(str::to_string).collect(),
        Err(_) => ["SystemRoot", "TEMP", "TMP", "LOCALAPPDATA"]
            .iter()
            .map(|s| s.to_string())
            .collect(),
    };
    let mut env: Vec<u16> = Vec::new();
    for k in &keys {
        if let Some(v) = std::env::var_os(k) {
            let mut kv = std::ffi::OsString::from(format!("{k}="));
            kv.push(v);
            env.extend(kv.encode_wide());
            env.push(0);
        }
    }
    env.push(0);
    if env.len() == 1 {
        env.push(0);
    }

    let env_ptr = if diag("DAEMONICA_DIAG_INHERIT_ENV") {
        std::ptr::null()
    } else {
        env.as_ptr() as *const c_void
    };
    let app = wide(cfg.plugin_exe.as_os_str());
    let mut cmdline = format!("\"{}\"", cfg.plugin_exe.display());
    for a in &cfg.args {
        // Testargumente enthalten keine Anführungszeichen; Produktcode muss korrekt quoten.
        cmdline.push_str(&format!(" \"{a}\""));
    }
    let mut cmdline = wide(OsStr::new(&cmdline));
    let cwd = wide(cfg.plugin_dir.as_os_str());
    let mut pi: PROCESS_INFORMATION = unsafe { std::mem::zeroed() };
    let ok = unsafe {
        CreateProcessW(
            app.as_ptr(),
            cmdline.as_mut_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            1, // vererben – aber nur die Handles aus der Handle-Liste
            // DETACHED_PROCESS: keine Konsole. Sonst startet Windows conhost.exe als
            // zweiten Prozess im Job, und das Limit „1 Prozess“ lässt den Start scheitern.
            EXTENDED_STARTUPINFO_PRESENT | CREATE_UNICODE_ENVIRONMENT | DETACHED_PROCESS,
            env_ptr,
            cwd.as_ptr(),
            &si.StartupInfo,
            &mut pi,
        )
    };
    if ok == 0 {
        return Err(last_err("CreateProcessW"));
    }
    let process = Owned(pi.hProcess);
    drop(Owned(pi.hThread));
    drop(attrs);
    // Kind-Enden im Agent schließen, sonst kommt nie EOF.
    drop(in_child);
    drop(out_child);
    drop(err_child);

    let overflow = Arc::new(AtomicBool::new(false));
    let take = |o: Owned| {
        let h = o.0;
        std::mem::forget(o);
        unsafe { File::from_raw_handle(h as _) }
    };
    feed(take(in_parent), input.to_vec());
    let out = capture(take(out_parent), cfg.limits.max_output, overflow.clone());
    let err = capture(take(err_parent), cfg.limits.max_output, overflow.clone());

    let exit = loop {
        if overflow.load(Ordering::SeqCst) {
            unsafe { TerminateJobObject(job.0, 1) };
            unsafe { WaitForSingleObject(process.0, 5000) };
            break Exit::Killed(KillReason::OutputLimit);
        }
        if start.elapsed() > cfg.limits.wall_timeout {
            unsafe { TerminateJobObject(job.0, 1) };
            unsafe { WaitForSingleObject(process.0, 5000) };
            break Exit::Killed(KillReason::WallTimeout);
        }
        if unsafe { WaitForSingleObject(process.0, 2) } == WAIT_OBJECT_0 {
            let mut code: u32 = 0;
            unsafe { GetExitCodeProcess(process.0, &mut code) };
            break Exit::Code(code as i64);
        }
    };
    let elapsed = start.elapsed();

    let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = unsafe { std::mem::zeroed() };
    let peak = if unsafe {
        QueryInformationJobObject(
            job.0,
            JobObjectExtendedLimitInformation,
            &mut info as *mut _ as *mut c_void,
            std::mem::size_of_val(&info) as u32,
            std::ptr::null_mut(),
        )
    } != 0
    {
        Some(info.PeakProcessMemoryUsed as u64)
    } else {
        None
    };
    drop(job); // KILL_ON_JOB_CLOSE: alles, was noch läuft, endet jetzt
    let stdout = out.handle.join().unwrap_or_default();
    let stderr = err.handle.join().unwrap_or_default();
    Ok(RunOutput {
        exit,
        stdout,
        stderr,
        elapsed,
        peak_memory: peak,
    })
}
