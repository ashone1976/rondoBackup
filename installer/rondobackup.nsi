; Installazione guidata di RondoBackup (per l'utente corrente, senza privilegi).
; Compilazione: makensis -DVERSION=v0.4.2 -DNUMVER=0.4.2 -DSRC=<cartella con gli exe> -DOUTFILE=<setup.exe> installer/rondobackup.nsi
Target amd64-unicode
SetCompressor /SOLID lzma
RequestExecutionLevel user

!include "MUI2.nsh"
!include "LogicLib.nsh"

!define APP "RondoBackup"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\RondoBackup"

Name "${APP}"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\RondoBackup"
BrandingText "${APP} ${VERSION}"
VIProductVersion "${NUMVER}.0"
VIAddVersionKey /LANG=1040 "ProductName" "${APP}"
VIAddVersionKey /LANG=1040 "FileDescription" "Installazione di ${APP}"
VIAddVersionKey /LANG=1040 "FileVersion" "${NUMVER}"
VIAddVersionKey /LANG=1040 "ProductVersion" "${NUMVER}"
VIAddVersionKey /LANG=1040 "CompanyName" "Rondo"
VIAddVersionKey /LANG=1040 "LegalCopyright" "Rondo"

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_ABORTWARNING
!define MUI_WELCOMEFINISHPAGE_BITMAP "welcome.bmp"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "welcome.bmp"
!define MUI_HEADERIMAGE
!define MUI_HEADERIMAGE_RIGHT
!define MUI_HEADERIMAGE_BITMAP "header.bmp"
!define MUI_HEADERIMAGE_UNBITMAP "header.bmp"
!define MUI_WELCOMEPAGE_TITLE "Installazione di ${APP} ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Backup cifrati del PC verso lo Storage Box.$\r$\n$\r$\nSe RondoBackup è già installato viene aggiornato: configurazione, lavori e chiavi restano come sono. Se l'unità cifrata è aperta, viene chiusa dopo aver caricato le ultime modifiche."
!define MUI_FINISHPAGE_RUN "$INSTDIR\RondoBackup.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Avvia RondoBackup"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "Italian"

; Chiude RondoBackup in modo ordinato (l'unità cifrata carica le modifiche e
; si smonta), poi termina quello che resta dei suoi processi.
!macro CloseApp
  DetailPrint "Chiusura di RondoBackup in corso..."
  IfFileExists "$INSTDIR\RondoBackup.exe" 0 +2
    ExecWait '"$INSTDIR\RondoBackup.exe" --quit'
  nsExec::Exec `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "Get-Process RondoBackup -EA SilentlyContinue | Wait-Process -Timeout 180 -EA SilentlyContinue; Get-Process RondoBackup -EA SilentlyContinue | Stop-Process -Force; Get-Process rclone,restic -EA SilentlyContinue | Where-Object { $$_.Path -like '$INSTDIR*' } | Stop-Process -Force"`
  Pop $0
!macroend

Section "RondoBackup"
  !insertmacro CloseApp
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "${SRC}/RondoBackup.exe"
  File "${SRC}/restic.exe"
  File "${SRC}/rclone.exe"
  File "${SRC}/installa.ps1"
  File "${SRC}/LEGGIMI.txt"
  Delete "$INSTDIR\disinstalla.ps1"
  WriteUninstaller "$INSTDIR\Disinstalla RondoBackup.exe"

  CreateShortcut "$SMPROGRAMS\RondoBackup.lnk" "$INSTDIR\RondoBackup.exe" "" "$INSTDIR\RondoBackup.exe" 0 SW_SHOWNORMAL "" "Backup cifrati verso lo Storage Box"

  WriteRegStr HKCU "${UNKEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${NUMVER}"
  WriteRegStr HKCU "${UNKEY}" "Publisher" "Rondo"
  WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\RondoBackup.exe"
  WriteRegStr HKCU "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNKEY}" "UninstallString" '"$INSTDIR\Disinstalla RondoBackup.exe"'
  WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1

  IfFileExists "$SYSDIR\OpenSSH\ssh.exe" +2 0
    MessageBox MB_ICONEXCLAMATION "Client OpenSSH non trovato. Installalo da Impostazioni > Sistema > Funzionalità facoltative > Client OpenSSH."
SectionEnd

Section "Uninstall"
  !insertmacro CloseApp
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "RondoBackup"
  DeleteRegKey HKCU "${UNKEY}"
  DeleteRegKey HKCU "Software\Classes\AppUserModelId\Rondo.RondoBackup"
  Delete "$SMPROGRAMS\RondoBackup.lnk"
  RMDir /r "$LOCALAPPDATA\RondoBackup"
  Delete "$INSTDIR\RondoBackup.exe"
  Delete "$INSTDIR\restic.exe"
  Delete "$INSTDIR\rclone.exe"
  Delete "$INSTDIR\installa.ps1"
  Delete "$INSTDIR\disinstalla.ps1"
  Delete "$INSTDIR\LEGGIMI.txt"
  Delete "$INSTDIR\Disinstalla RondoBackup.exe"
  RMDir /r "$INSTDIR"
  MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "Programma rimosso. I backup sullo Storage Box non sono stati toccati.$\r$\n$\r$\nVuoi cancellare anche la configurazione ($APPDATA\RondoBackup)? Contiene la chiave SSH e le chiavi cifrate: senza, per riaccedere ai dati servono i kit di recupero." IDNO +2
    RMDir /r "$APPDATA\RondoBackup"
SectionEnd
