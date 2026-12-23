package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Con RONDO_FAKE_RESTIC il binario di test si comporta come restic: annota gli
// argomenti e per "ls" applica la stessa regola sui percorsi di restic.
func TestMain(m *testing.M) {
	if out := os.Getenv("RONDO_FAKE_RESTIC"); out != "" {
		os.Exit(fakeRestic(out, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeRestic(out string, args []string) int {
	b, _ := json.Marshal(args)
	f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\n", b)
	if slices.Contains(args, "snapshots") {
		fmt.Println(`[{"id":"8ebede16","paths":["C:\\Dati","D:\\"]}]`)
		return 0
	}
	if i := slices.Index(args, "restore"); i >= 0 {
		if strings.HasSuffix(args[i+1], os.Getenv("RONDO_FAKE_FAIL")) {
			fmt.Fprintln(os.Stderr, "Fatal: There were 1 errors")
			return 1
		}
		return 0
	}
	i := slices.Index(args, "ls")
	if i < 0 {
		return 0
	}
	dirs := args[i+3:]
	for _, dir := range dirs {
		if !strings.HasPrefix(dir, "/") {
			fmt.Fprintln(os.Stderr, "Fatal: All path filters must be absolute, starting with a forward slash '/'")
			return 1
		}
	}
	fmt.Println(`{"struct_type":"snapshot"}`)
	for _, p := range []string{"/C", "/C/Dati", "/C/Dati/a.txt", "/D"} {
		// Come restic: le cartelle richieste e i loro elementi diretti.
		if slices.Contains(dirs, p) || slices.Contains(dirs, path.Dir(p)) {
			fmt.Printf(`{"struct_type":"node","path":%q,"name":%q,"type":"dir"}`+"\n", p, path.Base(p))
		}
	}
	return 0
}

// fake restituisce un Restic finto e la funzione che legge i comandi eseguiti.
func fake(t *testing.T) (*Restic, func() [][]string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "args.json")
	t.Setenv("RONDO_FAKE_RESTIC", out)
	t.Setenv("RONDO_FAKE_FAIL", "nessuno")
	return &Restic{Bin: exe}, func() [][]string {
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		var cmds [][]string
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var args []string
			if err := json.Unmarshal([]byte(line), &args); err != nil {
				t.Fatal(err)
			}
			cmds = append(cmds, args[4:]) // senza -r e -o
		}
		return cmds
	}
}

func TestList(t *testing.T) {
	r, _ := fake(t)
	for dir, want := range map[string]string{
		"":         "/C /D", // apertura di una versione
		"/":        "/C /D",
		"/C":       "/C/Dati",
		"/C/Dati/": "/C/Dati/a.txt",
	} {
		nodes, err := r.List(context.Background(), "8ebede16", dir)
		if err != nil {
			t.Errorf("List(%q): %v", dir, err)
			continue
		}
		var got []string
		for _, n := range nodes {
			got = append(got, n.Path)
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("List(%q) = %q, atteso %q", dir, s, want)
		}
	}
}

func TestRestore(t *testing.T) {
	r, cmds := fake(t)
	if err := r.Restore(context.Background(), "8ebede16", "out", nil, true); err != nil {
		t.Fatal(err)
	}
	// La cartella C non è stata salvata: restic non deve toccarne i permessi.
	want := [][]string{
		{"snapshots", "--json", "8ebede16"},
		{"ls", "--json", "8ebede16", "/", "/C"},
		{"restore", "8ebede16:/", "--target", "out", "--include", "/D", "--verify"},
		{"restore", "8ebede16:/C", "--target", filepath.Join("out", "C"), "--include", "/Dati", "--verify"},
	}
	if got := cmds(); !reflect.DeepEqual(got, want) {
		t.Errorf("comandi:\n%q\nattesi:\n%q", got, want)
	}
}

func TestRestoreIncludes(t *testing.T) {
	r, cmds := fake(t)
	if err := r.Restore(context.Background(), "8ebede16", "out", []string{"/C/Dati/foto [1]/doc[2].txt"}, true); err != nil {
		t.Fatal(err)
	}
	got := cmds()
	want := []string{"restore", "8ebede16:/C", "--target", filepath.Join("out", "C"),
		"--include", "/Dati/foto [[]1]/doc[[]2].txt", "--verify"}
	if len(got) != 3 || !slices.Equal(got[2], want) {
		t.Errorf("comandi %q, atteso %q", got, want)
	}
}

// Un errore vero va segnalato, senza rinunciare alle altre cartelle.
func TestRestoreError(t *testing.T) {
	r, cmds := fake(t)
	t.Setenv("RONDO_FAKE_FAIL", ":/")
	if err := r.Restore(context.Background(), "8ebede16", "out", nil, true); err == nil {
		t.Error("errore di restic non segnalato")
	}
	if n := len(cmds()); n != 4 {
		t.Errorf("%d comandi, attesi 4", n)
	}
}

func TestFoldersAbove(t *testing.T) {
	for _, c := range []struct{ paths, want []string }{
		{[]string{`C:\Users\aless\ccnetSETUP`}, []string{"/", "/C", "/C/Users", "/C/Users/aless"}},
		{[]string{`C:\`}, []string{"/"}},
		{[]string{`C:\Users`, `C:\Users\aless\x`, `D:\Foto\`}, []string{"/", "/C", "/D"}},
		{[]string{"/home/ale/doc"}, []string{"/", "/home", "/home/ale"}},
	} {
		if got := foldersAbove(c.paths); !slices.Equal(got, c.want) {
			t.Errorf("foldersAbove(%q) = %q, atteso %q", c.paths, got, c.want)
		}
	}
}

func TestSplitRestore(t *testing.T) {
	items := []string{"/C/Users/aless/a", "/C/Users/aless/b", "/D/x"}
	for _, c := range []struct {
		includes []string
		want     []restorePart
	}{
		{nil, []restorePart{{"/C/Users/aless", []string{"/a", "/b"}}, {"/D", []string{"/x"}}}},
		{[]string{"/C/Users"}, []restorePart{{"/C/Users/aless", []string{"/a", "/b"}}}},
		{[]string{"/C/Users/aless/a/f.txt", "/D"}, []restorePart{{"/C/Users/aless", []string{"/a/f.txt"}}, {"/D", []string{"/x"}}}},
	} {
		got, err := splitRestore(items, c.includes)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitRestore(%q) = %v, %v; atteso %v", c.includes, got, err, c.want)
		}
	}
	if _, err := splitRestore(items, []string{"/C/Users/altro"}); err == nil {
		t.Error("elemento inesistente accettato")
	}
}
