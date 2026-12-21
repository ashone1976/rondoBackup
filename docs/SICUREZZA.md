# Sicurezza di RondoBackup

Obiettivo: nessuno tranne il proprietario del kit di recupero può leggere i backup, nemmeno chi ha accesso allo Storage Box o al traffico di rete.

## Cifratura dei dati (restic)

- Ogni blocco di dati è cifrato con **AES-256 in modalità CTR** e autenticato con **Poly1305-AES**: una modifica o corruzione viene rilevata.
- La chiave master (casuale) è a sua volta cifrata con una chiave derivata dalla password del repository tramite **scrypt** (funzione lenta e costosa in memoria, contro i tentativi a forza bruta).
- Sullo Storage Box finiscono solo file con nomi casuali (hash) e contenuto cifrato: nomi dei file, cartelle, dimensioni dei singoli file e date sono anch'essi cifrati.
- La password del repository è generata dall'app: **256 bit casuali** (43 caratteri), molto oltre ciò che è attaccabile a forza bruta.

## Password sul PC (DPAPI)

- La password del repository e quella SMTP sono salvate nel file di configurazione **cifrate con DPAPI** di Windows, legate all'account utente: copiare `config.json` su un altro PC o leggerlo da un altro utente non permette di recuperarle.
- Il **kit di recupero** è l'unica copia leggibile della password. Va stampato e conservato lontano dal PC. Se si perde il kit **e** il PC, i backup non sono più recuperabili da nessuno.

## Trasporto (SSH/SFTP)

- Accesso allo Storage Box con una **chiave Ed25519** generata sul PC; la password dello Storage Box serve una sola volta per installarla e non viene salvata.
- La chiave privata è leggibile solo dall'utente (ACL ristretta).
- La chiave del server viene **fissata** dopo che l'utente ne ha confermato l'impronta: un server con chiave diversa viene rifiutato (protezione man-in-the-middle).
- Cifrari SSH limitati a `chacha20-poly1305` e `aes256-gcm`; autenticazione a password disabilitata nelle connessioni di backup.
- Anche se il canale SSH venisse compromesso, i dati restano cifrati da restic.

## Pannello di controllo

- In ascolto solo su `127.0.0.1`, porta casuale.
- Accesso con token casuale a 256 bit, consegnato al browser solo dalla tray e salvato in un cookie `HttpOnly; SameSite=Strict`.
- Ogni API richiede un'intestazione personalizzata (anti-CSRF) e un header `Host` esatto (anti DNS-rebinding).
- Content-Security-Policy restrittiva, nessun contenuto esterno.

## Email

- Solo connessioni cifrate: TLS implicito (465) o STARTTLS obbligatorio (587). Un server senza STARTTLS viene rifiutato.

## Raccomandazioni operative

1. **Sub-account Hetzner dedicato** per ogni PC, limitato alla sua cartella: un PC compromesso non vede i backup di Proxmox né quelli degli altri PC.
2. **Snapshot automatici dello Storage Box** attivi nel pannello Hetzner: proteggono anche da un ransomware che, dal PC, cancellasse i backup (il sub-account non può cancellare gli snapshot).
3. Lasciare attiva la **verifica periodica** dell'integrità (predefinita: ogni 30 giorni, 5% dei dati riletti).
4. Fare ogni tanto una **prova di ripristino** su una cartella di test.
5. Conservare il kit di recupero in due luoghi (es. cassaforte e gestore di password).

## Limiti noti

- VSS (file aperti) richiede l'avvio come amministratore; senza, i file bloccati vengono saltati e segnalati.
- La chiave SSH privata non ha passphrase (serve per i backup non presidiati): dà accesso solo ai dati cifrati del sub-account.
