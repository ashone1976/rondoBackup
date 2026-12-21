# Installa RondoBackup per l'utente corrente (nessun privilegio richiesto).
# Uso: tasto destro > "Esegui con PowerShell", oppure:
#   powershell -ExecutionPolicy Bypass -File .\installa.ps1
$ErrorActionPreference = 'Stop'
trap {
    Write-Host ""
    Write-Host "ERRORE: $_" -ForegroundColor Red
    Read-Host "Premi Invio per chiudere"
    exit 1
}
$src = Split-Path -Parent $MyInvocation.MyCommand.Path
foreach ($f in 'RondoBackup.exe', 'restic.exe', 'rclone.exe') {
    if (-not (Test-Path (Join-Path $src $f))) {
        throw "$f non trovato accanto a installa.ps1. Usa lo zip della release (RondoBackup-...-windows-amd64.zip), non il codice sorgente scaricato da GitHub."
    }
}
$dst = Join-Path $env:LOCALAPPDATA 'Programs\RondoBackup'

Get-Process RondoBackup -ErrorAction SilentlyContinue | Stop-Process -Force
New-Item -ItemType Directory -Force -Path $dst | Out-Null
$exes = 'RondoBackup.exe', 'restic.exe', 'rclone.exe'
foreach ($f in $exes) {
    Copy-Item (Join-Path $src $f) -Destination $dst -Force
    Unblock-File (Join-Path $dst $f)
}

if (-not (Test-Path "$env:SystemRoot\System32\OpenSSH\ssh.exe")) {
    Write-Warning "Client OpenSSH non trovato. Installalo da Impostazioni > Sistema > Funzionalità facoltative > Client OpenSSH."
}

if (-not (Test-Path "${env:ProgramFiles(x86)}\WinFsp\bin\winfsp-x64.dll")) {
    Write-Warning "WinFsp non installato: serve solo per l'unità cifrata. Scaricalo da https://winfsp.dev/rel/"
}

$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'RondoBackup.lnk'
$sh = New-Object -ComObject WScript.Shell
$s = $sh.CreateShortcut($lnk)
$s.TargetPath = Join-Path $dst 'RondoBackup.exe'
$s.WorkingDirectory = $dst
$s.Description = 'Backup cifrati verso Hetzner Storage Box'
$s.Save()

Write-Host "RondoBackup installato in $dst" -ForegroundColor Green
Start-Process (Join-Path $dst 'RondoBackup.exe')
Write-Host "Il pannello si apre nel browser; l'icona dello scudo è nella barra delle applicazioni."
Read-Host "Premi Invio per chiudere"
