// Package vault monta una cartella di una destinazione come unità cifrata
// (es. R:) usando rclone crypt su SFTP e WinFsp.
//
// Cifratura: rclone crypt (XSalsa20-Poly1305 per i contenuti, EME/AES-256 per
// i nomi di file e cartelle). Le due password di rclone sono 2×256 bit casuali
// (la "chiave della cartella"), mai derivate dal codice dell'utente: chi
// ottiene i file dal server non ha nulla da indovinare.
//
// La chiave della cartella è salvata sul PC cifrata due volte: AES-256-GCM con
// una chiave derivata dal codice tramite Argon2id, poi DPAPI. Un codice
// sbagliato fa fallire l'autenticazione GCM e la cartella non viene montata.
package vault

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// Parametri Argon2id (circa 0,5-1 s su un PC moderno).
const (
	argonTime    = 4
	argonMemory  = 128 * 1024 // KiB = 128 MiB
	argonThreads = 4
	saltLen      = 16
	secretLen    = 64 // 32 byte password + 32 byte password2 (salt) di rclone crypt
	minCodeLen   = 8
)

// exitDirNotFound è il codice di uscita di rclone se la cartella non esiste.
const exitDirNotFound = 3

// ErrWrongCode indica un codice errato.
var ErrWrongCode = errors.New("codice errato")

// Secret è la chiave della cartella cifrata.
type Secret [secretLen]byte

// Passwords restituisce le due password (in chiaro) per rclone crypt.
func (s *Secret) Passwords() (string, string) {
	return base64.RawURLEncoding.EncodeToString(s[:32]), base64.RawURLEncoding.EncodeToString(s[32:])
}

// NewSecret genera una nuova chiave casuale.
func NewSecret() (*Secret, error) {
	var s Secret
	if _, err := rand.Read(s[:]); err != nil {
		return nil, err
	}
	return &s, nil
}

// ParseSecret ricostruisce la chiave dalle due chiavi scritte nel kit di
// recupero. Spazi e a capo, facili da aggiungere copiando, vengono ignorati.
func ParseSecret(key1, key2 string) (*Secret, error) {
	var s Secret
	for i, k := range []string{key1, key2} {
		b, err := base64.RawURLEncoding.Strict().DecodeString(strings.Join(strings.Fields(k), ""))
		if err != nil || len(b) != secretLen/2 {
			return nil, fmt.Errorf("la chiave %d non è scritta correttamente: ricopiala dal kit dell'unità cifrata (43 caratteri, maiuscole e minuscole contano)", i+1)
		}
		copy(s[i*secretLen/2:], b)
		clear(b)
	}
	return &s, nil
}

// CheckCode verifica la robustezza minima di un codice.
func CheckCode(code string) error {
	if len([]rune(code)) < minCodeLen {
		return fmt.Errorf("il codice deve avere almeno %d caratteri", minCodeLen)
	}
	return nil
}

func kdf(code string, salt []byte) []byte {
	return argon2.IDKey([]byte(code), salt, argonTime, argonMemory, argonThreads, 32)
}

// Seal cifra la chiave con il codice: salt || nonce || ciphertext.
func Seal(s *Secret, code string) ([]byte, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(kdf(code, salt))
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append(salt, nonce...)
	return g.Seal(out, nonce, s[:], []byte("rondobackup-vault-v1")), nil
}

// Open decifra la chiave con il codice.
func Open(blob []byte, code string) (*Secret, error) {
	if len(blob) < saltLen+12+16+secretLen {
		return nil, errors.New("chiave della cartella danneggiata")
	}
	salt := blob[:saltLen]
	b, err := aes.NewCipher(kdf(code, salt))
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return nil, err
	}
	nonce := blob[saltLen : saltLen+g.NonceSize()]
	pt, err := g.Open(nil, nonce, blob[saltLen+g.NonceSize():], []byte("rondobackup-vault-v1"))
	if err != nil {
		return nil, ErrWrongCode
	}
	var s Secret
	copy(s[:], pt)
	for i := range pt {
		pt[i] = 0
	}
	return &s, nil
}

// Remote descrive la destinazione SFTP.
type Remote struct {
	Host       string
	Port       int
	User       string
	Path       string // cartella sul server, es. rondovault
	KeyFile    string
	KnownHosts string
	HostKeyAlg string // es. ssh-ed25519
}

// Rclone esegue rclone con la configurazione "al volo" passata solo tramite
// variabili d'ambiente del processo figlio (nessun file di configurazione).
type Rclone struct {
	Bin    string
	Remote Remote
	Log    io.Writer
}

// obscure trasforma una password nel formato richiesto da rclone.
func (r *Rclone) obscure(pw string) (string, error) {
	cmd := exec.Command(r.Bin, "obscure", "-")
	cmd.Stdin = strings.NewReader(pw)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("rclone obscure: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Rclone) env(s *Secret) ([]string, error) {
	p1, p2 := s.Passwords()
	o1, err := r.obscure(p1)
	if err != nil {
		return nil, err
	}
	o2, err := r.obscure(p2)
	if err != nil {
		return nil, err
	}
	rm := r.Remote
	env := append(os.Environ(),
		"RCLONE_CONFIG="+os.DevNull, // nessun file di configurazione
		"RCLONE_SFTP_HOST="+rm.Host,
		"RCLONE_SFTP_PORT="+strconv.Itoa(rm.Port),
		"RCLONE_SFTP_USER="+rm.User,
		"RCLONE_SFTP_KEY_FILE="+rm.KeyFile,
		"RCLONE_SFTP_KNOWN_HOSTS_FILE="+rm.KnownHosts,
		"RCLONE_SFTP_DISABLE_HASHCHECK=true",
		"RCLONE_SFTP_SHELL_TYPE=none",
		"RCLONE_SFTP_ASK_PASSWORD=false",
		"RCLONE_CRYPT_REMOTE=:sftp:"+rm.Path,
		"RCLONE_CRYPT_PASSWORD="+o1,
		"RCLONE_CRYPT_PASSWORD2="+o2,
		"RCLONE_CRYPT_FILENAME_ENCRYPTION=standard",
		"RCLONE_CRYPT_DIRECTORY_NAME_ENCRYPTION=true",
		"RCLONE_CRYPT_FILENAME_ENCODING=base32768",
	)
	if rm.HostKeyAlg != "" {
		env = append(env, "RCLONE_SFTP_HOST_KEY_ALGORITHMS="+rm.HostKeyAlg)
	}
	return env, nil
}

func (r *Rclone) logf(format string, a ...any) {
	if r.Log != nil {
		fmt.Fprintf(r.Log, time.Now().Format("2006-01-02 15:04:05 ")+"[cartella cifrata] "+format+"\n", a...)
	}
}

// Init crea la cartella remota e un file di controllo cifrato.
func (r *Rclone) Init(ctx context.Context, s *Secret) error {
	env, err := r.env(s)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, r.Bin, "mkdir", ":crypt:")
	cmd.Env = env
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("creazione cartella remota: %v %s", err, lastLines(string(out)))
	}
	r.logf("cartella remota inizializzata: %s", r.Remote.Path)
	return nil
}

// Check verifica che la cartella remota sia raggiungibile e leggibile con la chiave.
func (r *Rclone) Check(ctx context.Context, s *Secret) error {
	env, err := r.env(s)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, r.Bin, "lsf", "--max-depth", "1", ":crypt:")
	cmd.Env = env
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("cartella remota non raggiungibile: %v %s", err, lastLines(string(out)))
	}
	return nil
}

// Entries conta gli elementi nella cartella remota: tutti quelli presenti e
// quelli il cui nome si legge con la chiave. Una cartella che non esiste è vuota.
func (r *Rclone) Entries(ctx context.Context, s *Secret) (total, readable int, err error) {
	env, err := r.env(s)
	if err != nil {
		return 0, 0, err
	}
	count := func(remote string) (int, error) {
		cmd := exec.CommandContext(ctx, r.Bin, "lsf", "--max-depth", "1", remote)
		cmd.Env = env
		hideWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) && ee.ExitCode() == exitDirNotFound {
				return 0, nil
			}
			return 0, fmt.Errorf("cartella remota non raggiungibile: %v %s", err, lastLines(stderr.String()))
		}
		return bytes.Count(out, []byte("\n")), nil
	}
	if total, err = count(":sftp:" + r.Remote.Path); err != nil || total == 0 {
		return 0, 0, err
	}
	readable, err = count(":crypt:")
	return total, readable, err
}

// CopyProgress è l'avanzamento di una copia tra destinazioni.
type CopyProgress struct {
	Bytes      int64 `json:"bytes"`
	TotalBytes int64 `json:"totalBytes"`
	Files      int64 `json:"transfers"`
	TotalFiles int64 `json:"totalTransfers"`
	ETA        int64 `json:"eta"`
}

// Percent restituisce la percentuale copiata.
func (p CopyProgress) Percent() float64 {
	if p.TotalBytes == 0 {
		return 0
	}
	return float64(p.Bytes) / float64(p.TotalBytes) * 100
}

// sftpEnv definisce un remoto rclone con quel nome.
func (rm Remote) sftpEnv(name string) []string {
	p := "RCLONE_CONFIG_" + name + "_"
	env := []string{
		p + "TYPE=sftp",
		p + "HOST=" + rm.Host,
		p + "PORT=" + strconv.Itoa(rm.Port),
		p + "USER=" + rm.User,
		p + "KEY_FILE=" + rm.KeyFile,
		p + "KNOWN_HOSTS_FILE=" + rm.KnownHosts,
		p + "DISABLE_HASHCHECK=true",
		p + "SHELL_TYPE=none",
		p + "ASK_PASSWORD=false",
	}
	if rm.HostKeyAlg != "" {
		env = append(env, p+"HOST_KEY_ALGORITHMS="+rm.HostKeyAlg)
	}
	return env
}

// CopyTo copia la cartella cifrata, così com'è, su un'altra destinazione. I
// file già presenti e uguali vengono saltati, quindi una copia interrotta
// riprende da dove era. Nella destinazione non viene cancellato nulla.
func (r *Rclone) CopyTo(ctx context.Context, to *Rclone, progress func(CopyProgress)) error {
	cmd := exec.CommandContext(ctx, r.Bin, "copy", "SRC:"+r.Remote.Path, "DST:"+to.Remote.Path,
		"--create-empty-src-dirs", "--use-json-log", "--log-level", "NOTICE", "--stats", "1s", "--stats-log-level", "NOTICE")
	cmd.Env = append(os.Environ(), "RCLONE_CONFIG="+os.DevNull)
	cmd.Env = append(cmd.Env, r.Remote.sftpEnv("SRC")...)
	cmd.Env = append(cmd.Env, to.Remote.sftpEnv("DST")...)
	hideWindow(cmd)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	bindToParent(cmd)
	var problems []string
	sc := bufio.NewScanner(stderr)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var m struct {
			Level string        `json:"level"`
			Msg   string        `json:"msg"`
			Stats *CopyProgress `json:"stats"`
		}
		switch {
		case json.Unmarshal(sc.Bytes(), &m) != nil:
			problems = append(problems, sc.Text())
		case m.Stats != nil:
			if progress != nil {
				progress(*m.Stats)
			}
		case m.Level != "notice":
			problems = append(problems, strings.TrimSpace(m.Msg))
		}
		if len(problems) > 50 {
			problems = problems[len(problems)-50:]
		}
	}
	_, _ = io.Copy(io.Discard, stderr)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("copia dei file non riuscita: %v %s", err, lastLines(strings.Join(problems, "\n")))
	}
	r.logf("copia completata in %s", to.Remote.Path)
	return nil
}

// Mount è un'unità montata.
type Mount struct {
	cmd      *exec.Cmd
	rcAddr   string
	rcUser   string
	rcPass   string
	done     chan struct{}
	waitErr  error
	CacheDir string
	Point    string
	mu       sync.Mutex
	logBuf   bytes.Buffer
}

// MountOptions sono le opzioni di montaggio.
type MountOptions struct {
	Point        string // es. "R:"
	CacheDir     string
	CacheMaxSize string // es. "10G"
	VolumeName   string
}

func randToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Mount monta la cartella cifrata e attende che l'unità sia pronta.
func (r *Rclone) Mount(s *Secret, opt MountOptions) (*Mount, error) {
	env, err := r.env(s)
	if err != nil {
		return nil, err
	}
	// Un'eventuale cache rimasta da una sessione interrotta viene riusata:
	// può contenere modifiche non ancora caricate, che rclone carica ora.
	if err := os.MkdirAll(opt.CacheDir, 0o700); err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	m := &Mount{rcAddr: "127.0.0.1:" + strconv.Itoa(port), rcUser: "rb", rcPass: randToken(), done: make(chan struct{}), CacheDir: opt.CacheDir, Point: opt.Point}
	if opt.CacheMaxSize == "" {
		opt.CacheMaxSize = "10G"
	}
	args := []string{"mount", ":crypt:", opt.Point,
		"--volname", opt.VolumeName,
		"--cache-dir", opt.CacheDir,
		"--vfs-cache-mode", "full",
		"--vfs-cache-max-size", opt.CacheMaxSize,
		"--vfs-write-back", "2s",
		"--dir-cache-time", "30s",
		"--rc", "--rc-addr", m.rcAddr, "--rc-user", m.rcUser, "--rc-pass", m.rcPass,
		"--log-level", "NOTICE",
	}
	cmd := exec.Command(r.Bin, args...)
	cmd.Env = env
	cmd.Stdout = &m.logBuf
	cmd.Stderr = &m.logBuf
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	bindToParent(cmd)
	m.cmd = cmd
	go func() {
		m.waitErr = cmd.Wait()
		close(m.done)
	}()
	r.logf("montaggio in corso su %s", opt.Point)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-m.done:
			return nil, fmt.Errorf("montaggio fallito (WinFsp è installato? la lettera %s è libera?): %s", opt.Point, lastLines(m.Output()))
		case <-time.After(500 * time.Millisecond):
		}
		if isMounted(opt.Point) {
			r.logf("unità %s montata", opt.Point)
			return m, nil
		}
	}
	m.kill()
	return nil, errors.New("montaggio non completato entro 60 secondi: " + lastLines(m.Output()))
}

// Output restituisce il log di rclone.
func (m *Mount) Output() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.logBuf.String()
}

// Done si chiude quando rclone termina.
func (m *Mount) Done() <-chan struct{} { return m.done }

// Alive indica se rclone è ancora in esecuzione.
func (m *Mount) Alive() bool {
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

func (m *Mount) rcCall(method string) (*http.Response, error) {
	req, _ := http.NewRequest("POST", "http://"+m.rcAddr+"/"+method, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(m.rcUser, m.rcPass)
	c := &http.Client{Timeout: 5 * time.Second}
	return c.Do(req)
}

func (m *Mount) rc(method string) error {
	resp, err := m.rcCall(method)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Pending restituisce i file in attesa di caricamento sul server.
func (m *Mount) Pending() (int, error) {
	resp, err := m.rcCall("vfs/stats")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var st struct {
		DiskCache struct {
			UploadsInProgress int `json:"uploadsInProgress"`
			UploadsQueued     int `json:"uploadsQueued"`
		} `json:"diskCache"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return 0, err
	}
	return st.DiskCache.UploadsInProgress + st.DiskCache.UploadsQueued, nil
}

// Unmount attende che tutti i file siano caricati (fino a maxWait), poi
// smonta l'unità e cancella la cache locale. progress riceve il numero di
// file ancora da caricare.
func (m *Mount) Unmount(maxWait time.Duration, progress func(pending int)) error {
	var lastErr error
	deadline := time.Now().Add(maxWait)
	stable := 0
	for m.Alive() && time.Now().Before(deadline) {
		n, err := m.Pending()
		if err != nil {
			lastErr = err
			stable = 0
		} else {
			lastErr = nil
			if progress != nil {
				progress(n)
			}
			if n == 0 {
				stable++
				// Due letture a zero a distanza di oltre 2 s (write-back) → tutto caricato.
				if stable >= 2 {
					break
				}
			} else {
				stable = 0
			}
		}
		time.Sleep(1500 * time.Millisecond)
	}
	pendingLeft := stable < 2 && m.Alive()
	// core/quit fa smontare l'unità a rclone in modo pulito; se non risponde
	// entro 30 secondi il processo viene terminato.
	if m.Alive() {
		_ = m.rc("core/quit")
		select {
		case <-m.done:
		case <-time.After(30 * time.Second):
			m.kill()
			<-m.done
		}
	}
	if pendingLeft {
		// Non si cancella la cache: contiene modifiche non ancora caricate,
		// che rclone caricherà al prossimo sblocco.
		return fmt.Errorf("smontata con file non ancora caricati (verranno caricati al prossimo sblocco): %v", lastErr)
	}
	return os.RemoveAll(m.CacheDir)
}

func (m *Mount) kill() {
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
}

func lastLines(s string) string {
	s = strings.TrimSpace(s)
	lines := strings.Split(s, "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	return strings.Join(lines, "\n")
}
