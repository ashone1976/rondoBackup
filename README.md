# RondoBackup

Backup personalizzati e **cifrati end-to-end** dal PC verso **fino a 3 destinazioni** (Hetzner Storage Box, NAS in casa o remoto, altro server con SSH/SFTP), con icona nella tray di Windows, pianificazione libera e notifiche email.

I file vengono cifrati sul PC prima di partire: il server (e chiunque vi acceda) vede solo blocchi opachi con nomi casuali. Dettagli in [docs/SICUREZZA.md](docs/SICUREZZA.md).

## Funzioni

- **Fino a 3 destinazioni** indipendenti: per ogni lavoro scegli una o più destinazioni, e scegli su quale sta l'unità cifrata. Se una non risponde, il backup prosegue sulle altre.
- **Lavori di backup** con cartelle, esclusioni (`*.tmp`, `node_modules`, ...) e limite di dimensione dei file.
- **Pianificazione per lavoro**: ogni N minuti/ore, ogni giorno a orari scelti, giorni della settimana; recupero delle esecuzioni perse a PC spento.
- **Versioni**: conservazione configurabile (ultime N, giornaliere, settimanali, mensili, annuali), deduplica e compressione.
- **File aperti** (Outlook, database) con le copie shadow di Windows (VSS), avviando l'app come amministratore.
- **Ripristino** dal pannello: scegli la versione, sfoglia, seleziona file o cartelle, ripristina in una cartella a scelta con verifica.
- **Verifica periodica dell'integrità** (rilettura di una percentuale dei dati) e pulizia dello spazio.
- **Email** in caso di errore (e opzionalmente di avviso o successo), solo su connessione TLS.
- **Unità cifrata** (es. `R:`): una cartella della destinazione scelta montata come disco, sbloccata con un codice all'avvio. Contenuti e nomi cifrati sul PC con rclone crypt; all'uscita le modifiche vengono caricate, l'unità smontata e la cache locale cancellata. Se il codice è impostato serve anche per aprire l'app; i backup pianificati continuano comunque.
- **Icona nella tray** con stato a colori: verde ok, blu in corso, rosso errore, arancio configurazione da completare.
- **Notifiche di Windows** su errori e avvisi, anche se l'email non è configurata.
- **Spegnimento sicuro**: allo spegnimento o riavvio del PC l'app interrompe il backup in corso, carica le modifiche dell'unità cifrata e la smonta prima di chiudersi.
- **Aggiornamenti automatici** dalle release GitHub: l'app controlla ogni 12 ore e installa solo pacchetti con firma Ed25519 valida.
- **Disinstallazione** da *Impostazioni > App installate* (i dati e la configurazione si possono conservare).

## Installazione (Windows 10/11)

1. Scarica lo zip dalla pagina *Releases* (o dagli *Artifacts* della build) ed estrailo.
2. Tasto destro su `installa.ps1` > **Esegui con PowerShell**. Installa in `%LOCALAPPDATA%\Programs\RondoBackup` senza privilegi di amministratore.
3. Nel pannello che si apre segui **Destinazioni**:
   1. nome, indirizzo, porta, utente e cartella remota. Storage Box: `uXXXXXX.your-storagebox.de`, porta `23`, meglio un sub-account. NAS o altro server: di solito porta `22`, con un utente dedicato;
   2. verifica l'impronta della chiave del server e confermala;
   3. installa la chiave SSH del PC inserendo una volta la password dell'utente (non viene salvata);
   4. crea il repository e **conserva il kit di recupero** (ogni destinazione ha il suo).
4. Crea un lavoro in **Lavori di backup** e premi *Esegui ora* per il primo backup.

Per aggiornare una versione già installata basta rieseguire `installa.ps1` della nuova versione (chiude l'app in modo sicuro e conserva la configurazione). Dalla 0.3 in poi gli aggiornamenti arrivano anche dal pannello, in **Impostazioni > Versione e aggiornamenti**.

Per l'unità cifrata installa una volta [WinFsp](https://winfsp.dev/rel/) (richiede amministratore), poi usa la pagina **Unità cifrata** del pannello.

Sullo Storage Box deve essere attivo il **supporto SSH** (pannello Hetzner > Storage Box > Impostazioni). Su un NAS vanno attivati **SSH e SFTP**: le sole cartelle condivise di Windows (SMB) non bastano. Se il NAS non permette di installare la chiave dal pannello, copia la chiave pubblica e aggiungila alle chiavi autorizzate dell'utente. Per un NAS fuori casa usa una VPN, meglio che aprire la porta SSH su Internet.

### Più destinazioni

- Ogni destinazione ha un repository, una password e un **kit di recupero** propri: conservali tutti.
- Su un PC nuovo l'unità cifrata si ricollega a parte dai backup: aggiungi la sua destinazione (passi 1, 2 e 3), poi **Unità cifrata > Ricollega un'unità esistente** con cartella e due chiavi del kit dell'unità.
- L'unità cifrata sta su una destinazione alla volta. Da **Unità cifrata > Dove sta l'unità** la sposti: l'app copia i file già cifrati passando dal PC, poi la riapre dal posto nuovo. I file nel posto vecchio restano: cancellali tu quando hai controllato che sia tutto a posto.
- Togliere una destinazione dall'app non cancella nulla sul server.
- Chi aggiorna da una versione con una sola destinazione la ritrova già configurata, con i suoi lavori e l'unità. Dopo l'aggiornamento le versioni precedenti non leggono più la configurazione: per tornare indietro servono i kit di recupero.

## Architettura

```
RondoBackup.exe (Go)
├── tray (fyne.io/systray)         icona, menu, stato
├── pannello web su 127.0.0.1      token casuale + cookie HttpOnly + header anti-CSRF
├── scheduler                      controlla ogni 30 s i lavori da eseguire
├── engine → restic.exe            cifratura, deduplica, compressione, snapshot
│     └── ssh.exe (OpenSSH Windows) trasporto SFTP verso le destinazioni
├── vault → rclone.exe + WinFsp    unità cifrata R: (rclone crypt su SFTP)
├── secret (DPAPI)                 password del repository e SMTP cifrate per l'utente Windows
└── notify (SMTP TLS/STARTTLS)     email di errore
```

| Percorso | Contenuto |
|---|---|
| `%APPDATA%\RondoBackup\config.json` | configurazione, cifrata con DPAPI |
| `%APPDATA%\RondoBackup\ssh\` | chiave Ed25519 del PC e impronta fissata di ogni server |
| `%APPDATA%\RondoBackup\logs\` | registro cifrato (si legge dalla sezione Registro dell'app) |
| `%LOCALAPPDATA%\RondoBackup\restic-cache\` | cache dei metadati (velocizza i backup) |

## Sviluppo

```bash
go test ./...                       # test
GOOS=windows go vet ./...           # controllo per Windows
VERSION=v0.1.0 scripts/build-windows.sh   # zip in dist/
go run ./cmd/rondobackup --headless --data /tmp/rb   # avvio senza tray (Linux/macOS)
```

La build GitHub Actions compila a ogni push e pubblica lo zip come release quando si crea un tag `v*`.
Per le release serve il segreto `RONDO_SIGNING_KEY` (seme Ed25519 in base64) nelle impostazioni del repository: il workflow firma `SHA256SUMS` con `cmd/signsums` e l'app verifica la firma con la chiave pubblica incorporata in `internal/update/update.go`. Senza segreto la release non viene pubblicata.

### Altri sistemi operativi

Il codice è già multipiattaforma (Go + restic): per macOS e Linux mancano solo l'avvio automatico (LaunchAgent / systemd user) e il pacchetto di installazione. Per **Android/iOS** la strada prevista è un'app Flutter che scrive nello stesso formato di repository restic, in modo che PC e telefono finiscano nello stesso archivio cifrato.
