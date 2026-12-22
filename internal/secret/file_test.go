//go:build !windows

package secret

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) string {
	t.Helper()
	old := KeyPath
	KeyPath = filepath.Join(t.TempDir(), "k")
	t.Cleanup(func() { KeyPath = old })
	return filepath.Join(t.TempDir(), "file")
}

func TestFileRoundTripAndPlain(t *testing.T) {
	p := setup(t)
	_ = os.WriteFile(p, []byte("in chiaro"), 0o600)
	if d, plain, err := ReadFile(p); err != nil || !plain || string(d) != "in chiaro" {
		t.Fatal(string(d), plain, err)
	}
	if err := WriteFile(p, []byte("segreto")); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p); bytes.Contains(raw, []byte("segreto")) {
		t.Error("contenuto in chiaro sul disco")
	}
	if d, plain, err := ReadFile(p); err != nil || plain || string(d) != "segreto" {
		t.Fatal(string(d), plain, err)
	}
}

func TestLogConvertAppendRotate(t *testing.T) {
	p := setup(t)
	_ = os.WriteFile(p, []byte("vecchia riga\n"), 0o600)
	_ = os.WriteFile(p+".1", []byte("ancora prima\n"), 0o600)
	for _, s := range []string{"uno\n", "due\n"} {
		l, err := OpenLog(p, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		_ = l.Close()
	}
	// Una riga rimasta a metà non rovina le altre.
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("AAAA")
	_ = f.Close()
	l, err := OpenLog(p, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = l.Write([]byte("tre\n"))
	got, err := l.Text()
	if err != nil || !strings.HasPrefix(got, "vecchia riga\nuno\ndue\n(riga ") || !strings.HasSuffix(got, "tre\n") {
		t.Errorf("%q %v", got, err)
	}
	_ = l.Close()
	for _, f := range []string{p, p + ".1"} {
		raw, _ := os.ReadFile(f)
		if bytes.Contains(raw, []byte("riga")) || bytes.Contains(raw, []byte("prima")) {
			t.Errorf("%s è in chiaro", f)
		}
	}
	l, err = OpenLog(p, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := l.Text(); got != "" {
		t.Errorf("dopo la rotazione: %q", got)
	}
	_ = l.Close()
}
