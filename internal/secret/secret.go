// Package secret protegge i segreti salvati su disco.
//
// Su Windows usa DPAPI (CryptProtectData) legato all'utente corrente: il file
// di configurazione copiato su un altro PC o letto da un altro utente non
// permette di recuperare le password. Sugli altri sistemi usa AES-256-GCM con
// una chiave locale leggibile solo dall'utente (0600).
package secret

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// entropy è un'entropia aggiuntiva specifica dell'applicazione per DPAPI.
var entropy = []byte("rondobackup/v1/secret")

// Protect cifra plaintext e restituisce una stringa base64.
func Protect(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	out, err := protect([]byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

// Unprotect decifra una stringa prodotta da Protect.
func Unprotect(enc string) (string, error) {
	if enc == "" {
		return "", errors.New("segreto non impostato")
	}
	data, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	out, err := unprotect(data)
	if err != nil {
		return "", errors.New("impossibile decifrare il segreto: è stato creato da un altro utente o da un altro PC")
	}
	return string(out), nil
}

// RandomPassword genera una password casuale con 256 bit di entropia
// (43 caratteri base64url).
func RandomPassword() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
