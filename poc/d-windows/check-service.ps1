# PoC D – Dienst installieren, prüfen und wieder entfernen.
# Ausführen in einer PowerShell ALS ADMINISTRATOR:
#   .\check-service.ps1
# Zwei Arten:
# - Im Repository (poc\d-windows): baut den Dienst mit cargo (Rust nötig).
# - Fertiges Paket "poc-d-tpm-test" aus dem GitHub-Workflow: liegen
#   daemonica-poc-winsvc.exe (und keys-tests.exe) neben diesem Skript, werden
#   diese Programme genutzt. Rust ist dann nicht nötig.
# Das Skript installiert den Dienst als "DaemonicaPocAgent" (LocalSystem,
# manueller Start), prüft ihn und entfernt Dienst und Schlüssel am Ende wieder.
# Ergebnis: Zeilen "PASS"/"FAIL" und eine Zusammenfassung; Exit-Code 1 bei Fehlern.

$ErrorActionPreference = 'Stop'
$failures = 0
function Check($name, $ok, $detail) {
    if ($ok) { Write-Host "PASS  $name" } else { Write-Host "FAIL  $name  ($detail)"; $script:failures++ }
}

$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $isAdmin) {
    Write-Host 'Bitte PowerShell als Administrator starten (Rechtsklick > Als Administrator ausführen).'
    exit 1
}

$prebuilt = Join-Path $PSScriptRoot 'daemonica-poc-winsvc.exe'
$exe = $null
if (Test-Path $prebuilt) {
    Push-Location $PSScriptRoot
} else {
    Push-Location (Join-Path $PSScriptRoot 'agent')
}
try {
    if (Test-Path $prebuilt) {
        $exe = $prebuilt
        Write-Host "INFO  Fertiges Programm: $exe"
        $keysTests = Join-Path $PSScriptRoot 'keys-tests.exe'
        if (Test-Path $keysTests) {
            # Schlüsseltests (CSR, mTLS mit nicht exportierbarem Schlüssel, TPM falls vorhanden).
            $testOut = & $keysTests --nocapture --test-threads=1 2>&1 | Out-String
            $testExit = $LASTEXITCODE
            Write-Host $testOut
            Check 'Schlüsseltests (CSR und mTLS mit CNG-Schlüssel)' ($testExit -eq 0) "Exit-Code $testExit"
            if ($testOut -match 'TPM available') { Write-Host 'INFO  Schlüsseltests liefen auch mit dem TPM' }
        }
    } else {
        if (-not (Get-Command cargo -ErrorAction SilentlyContinue)) {
            throw 'cargo nicht gefunden. Entweder Rust installieren oder das fertige Paket "poc-d-tpm-test" nutzen (siehe README, Abschnitt 4).'
        }
        cargo build --quiet
        if ($LASTEXITCODE -ne 0) { throw 'cargo build fehlgeschlagen' }
        $exe = (Resolve-Path 'target\debug\daemonica-poc-winsvc.exe').Path
    }

    $probe = & $exe tpm-probe | ConvertFrom-Json
    Write-Host "INFO  TPM-Probe: $($probe | ConvertTo-Json -Compress)"
    if ($probe.tpm -eq 'available') {
        Check 'TPM-Schlüssel nicht exportierbar' ($probe.private_export -eq 'refused') $probe.private_export
        Check 'TPM-Schlüssel kann signieren' ($probe.sign_ok -eq $true) ''
    }

    & $exe install | Out-Host
    Start-Service DaemonicaPocAgent
    Check 'Dienst läuft' ((Get-Service DaemonicaPocAgent).Status -eq 'Running') (Get-Service DaemonicaPocAgent).Status

    $s1 = & $exe status | ConvertFrom-Json
    Write-Host "INFO  Status: $($s1 | ConvertTo-Json -Compress -Depth 5)"
    Check 'Dienst läuft als SYSTEM' ($s1.server.service_user -eq 'SYSTEM') $s1.server.service_user
    Check 'Client (GUI-Stellvertreter) läuft nicht als SYSTEM' ($s1.client_user -ne 'SYSTEM') $s1.client_user
    Check 'Privater Schlüssel nicht exportierbar' ($s1.server.private_export -like 'refused*') $s1.server.private_export
    Check 'Dienst kann mit dem Schlüssel signieren' ($s1.server.sign_ok -eq $true) ''
    $dacl = $s1.pipe_dacl
    Check 'Pipe-DACL geschützt (keine geerbten Einträge)' ($dacl.StartsWith('D:P')) $dacl
    Check 'Pipe-DACL: SYSTEM, Administratoren, interaktive Benutzer' (($dacl -match ';;;SY\)') -and ($dacl -match ';;;BA\)') -and ($dacl -match ';;;IU\)')) $dacl
    Check 'Pipe-DACL: kein Zugriff für Jeder/Authentifizierte/Anonym/Netzwerk' (-not ($dacl -match ';;;(WD|AU|AN|NU)\)')) $dacl
    $iu = [regex]::Match($dacl, '\(A;;([^;]*);;;IU\)').Groups[1].Value
    Check 'Pipe-DACL: interaktive Benutzer ohne Vollzugriff' ($iu -ne '' -and $iu -ne 'FA' -and $iu -ne 'GA') $iu
    # FILE_CREATE_PIPE_INSTANCE (0x4) erlaubt eigene Server-Instanzen -> Dienst-Imitation.
    $iuMask = if ($iu -like '0x*') { [Convert]::ToInt64($iu.Substring(2), 16) } else { -1 }
    Check 'Pipe-DACL: interaktive Benutzer dürfen keine Pipe-Instanz anlegen' (($iuMask -ge 0) -and (($iuMask -band 0x4) -eq 0)) $iu

    $sq = & $exe squat | ConvertFrom-Json
    Check 'Pipe-Name kann nicht von einem zweiten Prozess belegt werden' ($sq.squat -eq 'rejected') ($sq | ConvertTo-Json -Compress)

    $bogus = & $exe bogus | ConvertFrom-Json
    Check 'Unbekannte Anfrage wird abgelehnt' ($bogus.server.error -eq 'unknown request') ($bogus | ConvertTo-Json -Compress)

    Restart-Service DaemonicaPocAgent
    $s2 = & $exe status | ConvertFrom-Json
    Check 'Schlüssel bleibt nach Neustart erhalten' (($s2.server.public_key_sha256 -eq $s1.server.public_key_sha256) -and ($s2.server.key_created_now -eq $false)) "$($s1.server.public_key_sha256) / $($s2.server.public_key_sha256)"
    Write-Host "INFO  Schlüsselanbieter: $($s2.server.provider)"
}
finally {
    if ($exe -and (Get-Service DaemonicaPocAgent -ErrorAction SilentlyContinue)) { & $exe uninstall | Out-Host }
    Pop-Location
}

if ($failures -gt 0) { Write-Host "$failures Prüfung(en) fehlgeschlagen"; exit 1 }
Write-Host 'Alle Prüfungen bestanden'
