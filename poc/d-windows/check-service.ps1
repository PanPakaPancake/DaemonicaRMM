# PoC D – Dienst installieren, prüfen und wieder entfernen.
# Ausführen in einer PowerShell ALS ADMINISTRATOR im Ordner poc\d-windows:
#   .\check-service.ps1
# Das Skript baut den Dienst, installiert ihn als "DaemonicaPocAgent" (LocalSystem,
# manueller Start), prüft ihn und entfernt Dienst und Schlüssel am Ende wieder.
# Ergebnis: Zeilen "PASS"/"FAIL" und eine Zusammenfassung; Exit-Code 1 bei Fehlern.

$ErrorActionPreference = 'Stop'
$failures = 0
function Check($name, $ok, $detail) {
    if ($ok) { Write-Host "PASS  $name" } else { Write-Host "FAIL  $name  ($detail)"; $script:failures++ }
}

Push-Location (Join-Path $PSScriptRoot 'agent')
try {
    cargo build --quiet
    if ($LASTEXITCODE -ne 0) { throw 'cargo build fehlgeschlagen' }
    $exe = (Resolve-Path 'target\debug\daemonica-poc-winsvc.exe').Path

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
    if (Get-Service DaemonicaPocAgent -ErrorAction SilentlyContinue) { & $exe uninstall | Out-Host }
    Pop-Location
}

if ($failures -gt 0) { Write-Host "$failures Prüfung(en) fehlgeschlagen"; exit 1 }
Write-Host 'Alle Prüfungen bestanden'
