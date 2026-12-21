//go:build !windows

package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

// KeyPath è il percorso della chiave locale usata fuori da Windows.
var KeyPath = func() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "RondoBackup", "secret.key")
}()

func localKey() ([]byte, error) {
	if k, err := os.ReadFile(KeyPath); err == nil && len(k) == 32 {
		return k, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(KeyPath), 0o700); err != nil {
		return nil, err
	}
	return k, os.WriteFile(KeyPath, k, 0o600)
}

func aead() (cipher.AEAD, error) {
	k, err := localKey()
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func protect(data []byte) ([]byte, error) {
	g, err := aead()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, data, entropy), nil
}

func unprotect(data []byte) ([]byte, error) {
	g, err := aead()
	if err != nil {
		return nil, err
	}
	if len(data) < g.NonceSize() {
		return nil, errors.New("dati troppo corti")
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], entropy)
}
