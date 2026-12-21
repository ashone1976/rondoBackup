// signsums firma SHA256SUMS con la chiave Ed25519 delle release.
//
// Uso: RONDO_SIGNING_KEY=<seed base64> go run ./cmd/signsums SHA256SUMS
// Scrive SHA256SUMS.sig (firma base64).
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "uso: signsums SHA256SUMS")
		os.Exit(2)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("RONDO_SIGNING_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		fmt.Fprintln(os.Stderr, "RONDO_SIGNING_KEY mancante o non valida")
		os.Exit(1)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	key := ed25519.NewKeyFromSeed(seed)
	sig := ed25519.Sign(key, data)
	if err := os.WriteFile(os.Args[1]+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("firmato", os.Args[1], "con chiave", base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
}
