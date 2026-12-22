# Installa o aggiorna RondoBackup per l'utente corrente (nessun privilegio richiesto).
# Uso: doppio clic su installa.cmd, oppure:
#   powershell -ExecutionPolicy Bypass -File .\installa.ps1 [-Silenzioso]
param([switch]$Silenzioso)
$ErrorActionPreference = 'Stop'
trap {
    Write-Host ""
    Write-Host "ERRORE: $_" -ForegroundColor Red
    if (-not $Silenzioso) { Read-Host "Premi Invio per chiudere" }
    exit 1
}
$src = Split-Path -Parent $MyInvocation.MyCommand.Path
$exes = 'RondoBackup.exe', 'restic.exe', 'rclone.exe'
foreach ($f in $exes) {
    if (-not (Test-Path (Join-Path $src $f))) {
        throw "$f non trovato accanto a installa.ps1. Usa lo zip della release (RondoBackup-...-windows-amd64.zip), non il codice sorgente scaricato da GitHub."
    }
}
$dst = Join-Path $env:LOCALAPPDATA 'Programs\RondoBackup'

# Chiude la versione in esecuzione dandole il tempo di smontare l'unità cifrata.
$running = Get-Process RondoBackup -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "Chiusura di RondoBackup in corso (l'unità cifrata carica le ultime modifiche)..."
    $old = Join-Path $dst 'RondoBackup.exe'
    if (Test-Path $old) { & $old --quit | Out-Null }
    $running | Wait-Process -Timeout 180 -ErrorAction SilentlyContinue
    Get-Process RondoBackup -ErrorAction SilentlyContinue | Stop-Process -Force
}
Get-Process rclone, restic -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dst*" } | Stop-Process -Force

New-Item -ItemType Directory -Force -Path $dst | Out-Null
foreach ($f in $exes + 'disinstalla.ps1') {
    $p = Join-Path $src $f
    if (Test-Path $p) {
        Copy-Item $p -Destination $dst -Force
        Unblock-File (Join-Path $dst $f)
    }
}
$exe = Join-Path $dst 'RondoBackup.exe'
$version = (Get-Item $exe).VersionInfo.ProductVersion

if (-not (Test-Path "$env:SystemRoot\System32\OpenSSH\ssh.exe")) {
    Write-Warning "Client OpenSSH non trovato. Installalo da Impostazioni > Sistema > Funzionalità facoltative > Client OpenSSH."
}
if (-not (Test-Path "${env:ProgramFiles(x86)}\WinFsp\bin\winfsp-x64.dll")) {
    Write-Warning "WinFsp non installato: serve solo per l'unità cifrata. Scaricalo da https://winfsp.dev/rel/"
}

# Collegamento nel menu Start
$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'RondoBackup.lnk'
$sh = New-Object -ComObject WScript.Shell
$s = $sh.CreateShortcut($lnk)
$s.TargetPath = $exe
$s.WorkingDirectory = $dst
$s.Description = 'Backup cifrati verso Hetzner Storage Box'
$s.Save()

# Voce in "App installate" (disinstallazione)
$u = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\RondoBackup'
New-Item -Path $u -Force | Out-Null
Set-ItemProperty $u DisplayName 'RondoBackup'
Set-ItemProperty $u DisplayVersion $version
Set-ItemProperty $u Publisher 'Rondo'
Set-ItemProperty $u DisplayIcon $exe
Set-ItemProperty $u InstallLocation $dst
$unexe = Join-Path $dst 'Disinstalla RondoBackup.exe'
if (Test-Path $unexe) {
    # Installata con il setup: si tiene il suo programma di disinstallazione.
    Set-ItemProperty $u UninstallString "`"$unexe`""
} else {
    Set-ItemProperty $u UninstallString "powershell.exe -NoProfile -ExecutionPolicy Bypass -File `"$dst\disinstalla.ps1`""
}
Set-ItemProperty $u NoModify 1 -Type DWord
Set-ItemProperty $u NoRepair 1 -Type DWord

Write-Host "RondoBackup $version installato in $dst" -ForegroundColor Green
Start-Process $exe
if (-not $Silenzioso) {
    Write-Host "RondoBackup si apre; la sua icona è nella barra delle applicazioni, vicino all'orologio."
    Read-Host "Premi Invio per chiudere"
}
