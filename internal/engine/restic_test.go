package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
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
	if err := os.WriteFile(out, b, 0o600); err != nil {
		return 1
	}
	i := slices.Index(args, "ls")
	if i < 0 {
		return 0
	}
	dir := args[len(args)-1]
	if !strings.HasPrefix(dir, "/") {
		fmt.Fprintln(os.Stderr, "Fatal: All path filters must be absolute, starting with a forward slash '/'")
		return 1
	}
	fmt.Println(`{"struct_type":"snapshot"}`)
	for _, p := range []string{"/C", "/C/Dati", "/C/Dati/a.txt", "/D"} {
		// Come restic: la cartella richiesta e i suoi elementi diretti.
		if p == dir || path.Dir(p) == dir {
			fmt.Printf(`{"struct_type":"node","path":%q,"name":%q,"type":"dir"}`+"\n", p, path.Base(p))
		}
	}
	return 0
}

func fake(t *testing.T) (*Restic, func() []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "args.json")
	t.Setenv("RONDO_FAKE_RESTIC", out)
	return &Restic{Bin: exe}, func() []string {
		var args []string
		b, err := os.ReadFile(out)
		if err == nil {
			err = json.Unmarshal(b, &args)
		}
		if err != nil {
			t.Fatal(err)
		}
		return args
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

func TestRestoreIncludes(t *testing.T) {
	r, args := fake(t)
	err := r.Restore(context.Background(), "8ebede16", "out", []string{"/C/Dati/a.txt", "/C/foto [1]/doc[2].txt"}, true)
	if err != nil {
		t.Fatal(err)
	}
	a := args()
	got := a[slices.Index(a, "restore"):]
	want := []string{"restore", "8ebede16", "--target", "out",
		"--include", "/C/Dati/a.txt", "--include", "/C/foto [[]1]/doc[[]2].txt", "--verify"}
	if !slices.Equal(got, want) {
		t.Errorf("argomenti %q, attesi %q", got, want)
	}
}
