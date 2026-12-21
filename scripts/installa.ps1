# Installa RondoBackup per l'utente corrente (nessun privilegio richiesto).
# Uso: tasto destro > "Esegui con PowerShell", oppure:
#   powershell -ExecutionPolicy Bypass -File .\installa.ps1
$ErrorActionPreference = 'Stop'
$src = Split-Path -Parent $MyInvocation.MyCommand.Path
$dst = Join-Path $env:LOCALAPPDATA 'Programs\RondoBackup'

Get-Process RondoBackup -ErrorAction SilentlyContinue | Stop-Process -Force
New-Item -ItemType Directory -Force -Path $dst | Out-Null
Copy-Item (Join-Path $src 'RondoBackup.exe'), (Join-Path $src 'restic.exe') -Destination $dst -Force
Unblock-File (Join-Path $dst 'RondoBackup.exe'), (Join-Path $dst 'restic.exe')

if (-not (Test-Path "$env:SystemRoot\System32\OpenSSH\ssh.exe")) {
    Write-Warning "Client OpenSSH non trovato. Installalo da Impostazioni > Sistema > Funzionalità facoltative > Client OpenSSH."
}

$lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'RondoBackup.lnk'
$sh = New-Object -ComObject WScript.Shell
$s = $sh.CreateShortcut($lnk)
$s.TargetPath = Join-Path $dst 'RondoBackup.exe'
$s.WorkingDirectory = $dst
$s.Description = 'Backup cifrati verso Hetzner Storage Box'
$s.Save()

Write-Host "RondoBackup installato in $dst"
Start-Process (Join-Path $dst 'RondoBackup.exe')
