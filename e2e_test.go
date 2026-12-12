package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var bin string

// TestMain builds fiso once. When FISO_FAKE_EDITOR is set the test binary acts as $EDITOR instead.
func TestMain(m *testing.M) {
	if os.Getenv("FISO_FAKE_EDITOR") != "" {
		f, err := os.OpenFile(os.Args[len(os.Args)-1], os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			os.Exit(1)
		}
		f.WriteString("edited\n")
		f.Close()
		os.Exit(0)
	}
	dir, err := os.MkdirTemp("", "fiso-e2e-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "fiso")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func fiso(t *testing.T, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fiso %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fixture packs a small folder and returns the ISO path.
func fixture(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	write(t, filepath.Join(d, "src", "readme.txt"), "hello\n")
	write(t, filepath.Join(d, "src", ".disk", "info"), "dot\n")
	write(t, filepath.Join(d, "src", "docs", "Long File Name.md"), "# notes\n")
	write(t, filepath.Join(d, "src", "a", "b", "c", "d", "e", "f", "g", "h", "i", "deep.txt"), "deep\n")
	iso := filepath.Join(d, "test.iso")
	fiso(t, nil, "pack", filepath.Join(d, "src"), "-o", iso, "-label", "TEST")
	return iso
}

func TestPackListExtract(t *testing.T) {
	iso := fixture(t)
	ls := fiso(t, nil, "ls", iso)
	for _, want := range []string{"readme.txt", "docs/", "a/", ".disk/"} {
		if !strings.Contains(ls, want) {
			t.Errorf("ls missing %q:\n%s", want, ls)
		}
	}
	out := filepath.Join(t.TempDir(), "out")
	fiso(t, nil, "extract", iso, "-o", out)
	if got := read(t, filepath.Join(out, "docs", "Long File Name.md")); got != "# notes\n" {
		t.Errorf("long name content = %q", got)
	}
	if got := read(t, filepath.Join(out, ".disk", "info")); got != "dot\n" {
		t.Errorf("dot folder content = %q", got)
	}
	if got := read(t, filepath.Join(out, "a", "b", "c", "d", "e", "f", "g", "h", "i", "deep.txt")); got != "deep\n" {
		t.Errorf("deep content = %q", got)
	}
}

func TestAddRm(t *testing.T) {
	iso := fixture(t)
	local := filepath.Join(t.TempDir(), "new.txt")
	write(t, local, "new\n")
	fiso(t, nil, "add", iso, local, "/docs/new.txt")
	fiso(t, nil, "rm", iso, "/readme.txt")
	if ls := fiso(t, nil, "ls", iso, "/docs"); !strings.Contains(ls, "new.txt") {
		t.Errorf("added file missing:\n%s", ls)
	}
	if ls := fiso(t, nil, "ls", iso); strings.Contains(ls, "readme.txt") {
		t.Errorf("removed file still there:\n%s", ls)
	}
}

func editorEnv(t *testing.T) []string {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	return []string{"FISO_FAKE_EDITOR=1", "VISUAL=", "EDITOR=" + self, "HOME=" + home, "USERPROFILE=" + home}
}

func TestEditFileInPlace(t *testing.T) {
	iso := fixture(t)
	fiso(t, editorEnv(t), "edit", iso, "/readme.txt")
	out := t.TempDir()
	fiso(t, nil, "extract", iso, "/readme.txt", "-o", out)
	if got := read(t, filepath.Join(out, "readme.txt")); got != "hello\nedited\n" {
		t.Errorf("content = %q", got)
	}
}

func TestEditToNewFile(t *testing.T) {
	iso := fixture(t)
	newISO := filepath.Join(t.TempDir(), "new.iso")
	fiso(t, editorEnv(t), "edit", iso, "/docs/Long File Name.md", "-o", newISO)
	for p, want := range map[string]string{iso: "# notes\n", newISO: "# notes\nedited\n"} {
		out := t.TempDir()
		fiso(t, nil, "extract", p, "/docs/Long File Name.md", "-o", out)
		if got := read(t, filepath.Join(out, "Long File Name.md")); got != want {
			t.Errorf("%s: content = %q, want %q", p, got, want)
		}
	}
}

func TestRefusesUDF(t *testing.T) {
	iso := fixture(t)
	f, err := os.OpenFile(iso, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte("\x00BEA01\x01"), 30*2048)
	f.Close()
	out, err := exec.Command(bin, "rm", iso, "/readme.txt").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "UDF") {
		t.Fatalf("expected UDF refusal, got err=%v\n%s", err, out)
	}
}
