package secret

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// fileMagic è la prima riga dei file cifrati di RondoBackup.
const fileMagic = "RONDOBACKUP-CIFRATO-1\n"

// ReadFile legge un file scritto con WriteFile. Accetta anche i file in
// chiaro delle versioni precedenti: in quel caso plain è true.
func ReadFile(path string) (data []byte, plain bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	body, ok := bytes.CutPrefix(raw, []byte(fileMagic))
	if !ok {
		return raw, true, nil
	}
	out, err := Unprotect(strings.TrimSpace(string(body)))
	return []byte(out), false, err
}

// WriteFile cifra data e la scrive in path in modo atomico. Prima di
// sostituire il file controlla che si riesca a rileggere.
func WriteFile(path string, data []byte) error {
	enc, err := Protect(string(data))
	if err != nil {
		return err
	}
	if back, err := Unprotect(enc); err != nil || back != string(data) {
		return errors.New("la cifratura del file non è rileggibile: file non modificato")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(fileMagic+enc+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Log è un registro cifrato in cui si può solo aggiungere. La chiave è casuale
// e sta nella seconda riga, protetta con Protect; ogni scrittura diventa una
// riga cifrata a sé, così una chiusura improvvisa rovina al più l'ultima.
type Log struct {
	mu   sync.Mutex
	f    *os.File
	g    cipher.AEAD
	path string
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// OpenLog apre o crea il registro. Un registro in chiaro viene convertito; oltre
// maxSize il contenuto passa in path.1 e si ricomincia.
func OpenLog(path string, maxSize int64) (*Log, error) {
	if err := convertLog(path + ".1"); err != nil {
		return nil, err
	}
	if err := convertLog(path); err != nil {
		return nil, err
	}
	st, err := os.Stat(path)
	if err == nil && st.Size() > maxSize {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	g, err := logKey(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// Chiave illeggibile (altro utente o PC): si tiene da parte e si ricomincia.
		_ = os.Rename(path, path+".illeggibile")
		err = os.ErrNotExist
	}
	if err != nil {
		return createLog(path)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	// Se l'ultima riga è rimasta a metà, quella nuova parte comunque da capo.
	_, err = f.WriteString("\n")
	return &Log{f: f, g: g, path: path}, err
}

func createLog(path string) (*Log, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	enc, err := Protect(string(key))
	if err != nil {
		return nil, err
	}
	g, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.WriteString(fileMagic + enc + "\n")
	return &Log{f: f, g: g, path: path}, err
}

// logKey legge la chiave dall'intestazione di un registro cifrato.
func logKey(path string) (cipher.AEAD, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	if m, err := r.ReadString('\n'); err != nil || m != fileMagic {
		return nil, errors.New("intestazione del registro non valida")
	}
	enc, err := r.ReadString('\n')
	if err != nil {
		return nil, errors.New("intestazione del registro non valida")
	}
	key, err := Unprotect(strings.TrimSpace(enc))
	if err != nil {
		return nil, err
	}
	return newGCM([]byte(key))
}

// convertLog riscrive cifrato un registro in chiaro delle versioni precedenti.
func convertLog(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if bytes.HasPrefix(raw, []byte(fileMagic)) {
		return nil
	}
	l, err := createLog(path + ".tmp")
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		_, err = l.Write(raw)
	}
	if cerr := l.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Write aggiunge p al registro.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	nonce := make([]byte, l.g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return 0, err
	}
	line := base64.StdEncoding.EncodeToString(l.g.Seal(nonce, nonce, p, nil)) + "\n"
	if _, err := l.f.WriteString(line); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close chiude il file.
func (l *Log) Close() error { return l.f.Close() }

// Text restituisce il registro decifrato. Le righe rovinate vengono saltate.
func (l *Log) Text() (string, error) {
	l.mu.Lock()
	raw, err := os.ReadFile(l.path)
	l.mu.Unlock()
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(raw), "\n")
	var b strings.Builder
	n := l.g.NonceSize()
	for i, s := range lines {
		if i < 2 || s == "" {
			continue
		}
		c, err := base64.StdEncoding.DecodeString(s)
		if err == nil && len(c) > n {
			var pt []byte
			if pt, err = l.g.Open(nil, c[:n], c[n:], nil); err == nil {
				b.Write(pt)
				continue
			}
		}
		fmt.Fprintf(&b, "(riga %d illeggibile)\n", i+1)
	}
	return b.String(), nil
}
