# Sicurezza di RondoBackup

Obiettivo: nessuno tranne il proprietario del kit di recupero può leggere i backup, nemmeno chi ha accesso ai server di destinazione o al traffico di rete.

## Cifratura dei dati (restic)

- Ogni blocco di dati è cifrato con **AES-256 in modalità CTR** e autenticato con **Poly1305-AES**: una modifica o corruzione viene rilevata.
- La chiave master (casuale) è a sua volta cifrata con una chiave derivata dalla password del repository tramite **scrypt** (funzione lenta e costosa in memoria, contro i tentativi a forza bruta).
- Sul server finiscono solo file con nomi casuali (hash) e contenuto cifrato: nomi dei file, cartelle, dimensioni dei singoli file e date sono anch'essi cifrati.
- La password del repository è generata dall'app: **256 bit casuali** (43 caratteri), molto oltre ciò che è attaccabile a forza bruta.
- Ogni destinazione ha un repository e una password propri: chi ottiene la password di una non può leggere le altre.

## Unità cifrata (rclone crypt)

- Contenuti cifrati con **XSalsa20-Poly1305** (autenticato) a blocchi da 64 KiB; nomi di file e cartelle cifrati con **EME/AES-256**. Sul server non compare nulla in chiaro, nemmeno la struttura delle cartelle.
- La chiave della cartella è **casuale a 2×256 bit**, non derivata dal codice: chi copia i file dal server non ha un codice da indovinare.
- Sul PC la chiave è salvata cifrata con **AES-256-GCM** usando una chiave derivata dal codice con **Argon2id** (128 MiB, 4 passaggi), e poi ancora con **DPAPI**. Il codice non viene mai salvato.
- Codice errato: l'autenticazione GCM fallisce, l'unità non si monta e l'app non mostra i dati veri. Dopo 3 errori la verifica rallenta, fino a 20 s per tentativo; il contatore sopravvive al riavvio dell'app.
- Limite: il codice protegge ciò che mostra l'app. I file sul disco sono cifrati (vedi sotto) ma l'app deve poterli leggere senza codice, per i backup pianificati: un esperto che esegue programmi nello stesso account di Windows può quindi decifrarli, password del repository compresa.
- La chiave passa a rclone solo tramite variabili d'ambiente del processo figlio (nessun file di configurazione su disco).
- Il **kit di recupero dell'unità** (mostrato solo inserendo il codice) contiene le due chiavi e i comandi rclone per riaprire i file da qualsiasi PC, anche senza RondoBackup.
- Limite: mentre l'unità è sbloccata, i file aperti di recente stanno in chiaro nella cache locale (`%LOCALAPPDATA%\RondoBackup\vault-cache`), che viene cancellata alla chiusura. Se il PC si spegne di colpo la cache resta fino al successivo sblocco e blocco. Per proteggere anche questo caso attivare BitLocker sul disco del PC.
- Limite: se RondoBackup è avviato come amministratore, l'unità montata può non comparire nell'Esplora risorse dell'utente normale (comportamento di Windows).

## Password sul PC (DPAPI)

- La password del repository e quella SMTP sono salvate nel file di configurazione **cifrate con DPAPI** di Windows, legate all'account utente: copiare `config.json` su un altro PC o leggerlo da un altro utente non permette di recuperarle.
- L'intera configurazione (`config.json`), lo stato dei lavori (`state.json`) e il registro sono cifrati allo stesso modo: aprendo i file non si leggono nomi dei lavori, cartelle o indirizzo del server. Nei file `ssh\known_hosts*` i server compaiono solo come impronta, ma ce n'è uno per destinazione: si può capire quante sono, non quali. I file in chiaro delle versioni precedenti vengono convertiti al primo avvio; le versioni fino alla 0.4.3 non leggono quelli nuovi.
- Limite: mentre un backup o l'unità sono in funzione, l'indirizzo del server compare nella riga di comando dei processi `restic` e `ssh`.
- Limite: reimpostare la password di Windows da un altro account (non cambiarla) rende illeggibili i dati protetti da DPAPI: per ripartire servono i kit di recupero.
- Il **kit di recupero** è l'unica copia leggibile della password. Ce n'è uno per destinazione, da stampare e conservare lontano dal PC. Se si perde il kit **e** il PC, i backup non sono più recuperabili da nessuno.

## Trasporto (SSH/SFTP)

- Accesso alle destinazioni con una **chiave Ed25519** generata sul PC, la stessa per tutte; la password dell'utente serve una sola volta per installarla e non viene salvata.
- La chiave privata è leggibile solo dall'utente (ACL ristretta).
- La chiave di ogni server viene **fissata** dopo che l'utente ne ha confermato l'impronta: un server con chiave diversa viene rifiutato (protezione man-in-the-middle).
- Cifrari SSH limitati a `chacha20-poly1305` e `aes256-gcm`; autenticazione a password disabilitata nelle connessioni di backup.
- Anche se il canale SSH venisse compromesso, i dati restano cifrati da restic.

## Pannello di controllo

- In ascolto solo su `127.0.0.1`, porta casuale.
- Accesso con token casuale a 256 bit, consegnato al browser solo dalla tray e salvato in un cookie `HttpOnly; SameSite=Strict`.
- Ogni API richiede un'intestazione personalizzata (anti-CSRF) e un header `Host` esatto (anti DNS-rebinding).
- Content-Security-Policy restrittiva, nessun contenuto esterno.

## Aggiornamenti

- L'app scarica solo dalle release del repository GitHub ufficiale, via HTTPS.
- Ogni release contiene `SHA256SUMS` e la sua firma Ed25519 `SHA256SUMS.sig`. La chiave pubblica è incorporata nell'eseguibile; la chiave privata esiste solo come segreto di GitHub Actions e in una copia offline del proprietario.
- Prima di installare, l'app verifica la firma, poi l'hash dello zip, poi che contenga i tre eseguibili attesi. Qualunque errore blocca l'aggiornamento: un account GitHub compromesso non basta a distribuire codice, serve anche la chiave di firma.
- Durante l'aggiornamento l'unità cifrata viene chiusa in modo sicuro; i vecchi eseguibili restano come `.old` fino al riavvio riuscito, e in caso di errore vengono ripristinati.
- L'installazione è sempre confermata dall'utente: l'app avvisa, non installa da sola.

## Email

- Solo connessioni cifrate: TLS implicito (465) o STARTTLS obbligatorio (587). Un server senza STARTTLS viene rifiutato.

## Raccomandazioni operative

1. **Sub-account Hetzner dedicato** per ogni PC, limitato alla sua cartella: un PC compromesso non vede i backup di Proxmox né quelli degli altri PC.
2. **Snapshot automatici dello Storage Box** attivi nel pannello Hetzner: proteggono anche da un ransomware che, dal PC, cancellasse i backup (il sub-account non può cancellare gli snapshot).
3. Lasciare attiva la **verifica periodica** dell'integrità (predefinita: ogni 30 giorni, 5% dei dati riletti).
4. Fare ogni tanto una **prova di ripristino** su una cartella di test.
5. Usare su **NAS e server un utente dedicato**, senza diritti di amministratore, e attivare gli snapshot se il NAS li offre. Un NAS remoto si raggiunge meglio con una VPN.
6. Conservare i kit di recupero in due luoghi (es. cassaforte e gestore di password).

## Limiti noti

- VSS (file aperti) richiede l'avvio come amministratore; senza, i file bloccati vengono saltati e segnalati.
- La chiave SSH privata non ha passphrase (serve per i backup non presidiati): dà accesso a ciò che può fare l'utente scelto sulle destinazioni, per questo conviene che sia dedicato.
