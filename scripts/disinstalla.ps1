# Disinstalla RondoBackup per l'utente corrente.
$ErrorActionPreference = 'Continue'
$dst = Join-Path $env:LOCALAPPDATA 'Programs\RondoBackup'
$data = Join-Path $env:APPDATA 'RondoBackup'

Write-Host "Disinstallazione di RondoBackup" -ForegroundColor Cyan
if (Get-Process RondoBackup -ErrorAction SilentlyContinue) {
    Write-Host "RondoBackup è in esecuzione: chiudilo dall'icona nella barra delle applicazioni (Esci)," -ForegroundColor Yellow
    Write-Host "così l'unità cifrata carica le ultime modifiche e si smonta correttamente." -ForegroundColor Yellow
    Read-Host "Poi premi Invio per continuare"
    Get-Process RondoBackup -ErrorAction SilentlyContinue | Stop-Process -Force
}
Get-Process rclone, restic -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dst*" } | Stop-Process -Force

Remove-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name RondoBackup -ErrorAction SilentlyContinue
Remove-Item 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\RondoBackup' -Recurse -ErrorAction SilentlyContinue
Remove-Item 'HKCU:\Software\Classes\AppUserModelId\Rondo.RondoBackup' -Recurse -ErrorAction SilentlyContinue
Remove-Item (Join-Path ([Environment]::GetFolderPath('Programs')) 'RondoBackup.lnk') -ErrorAction SilentlyContinue
if (Get-ScheduledTask -TaskName RondoBackup -ErrorAction SilentlyContinue) {
    Write-Warning "C'è l'attività pianificata 'RondoBackup' (avvio come amministratore): rimuovila da Utilità di pianificazione."
}
Remove-Item (Join-Path $env:LOCALAPPDATA 'RondoBackup') -Recurse -Force -ErrorAction SilentlyContinue  # cache
Remove-Item $dst -Recurse -Force -ErrorAction SilentlyContinue

Write-Host ""
Write-Host "Programma rimosso. I backup sullo Storage Box NON sono stati toccati." -ForegroundColor Green
Write-Host "La configurazione in $data contiene la chiave SSH e le chiavi cifrate."
$r = Read-Host "Vuoi cancellare anche la configurazione? Servirebbero i kit di recupero per riaccedere ai dati (s/N)"
if ($r -match '^[sS]') {
    Remove-Item $data -Recurse -Force
    Write-Host "Configurazione cancellata."
} else {
    Write-Host "Configurazione mantenuta: reinstallando RondoBackup riparte da dove era."
}
Read-Host "Premi Invio per chiudere"
