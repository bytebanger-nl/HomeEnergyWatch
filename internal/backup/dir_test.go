package backup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

func TestCheckDirRefusesUnsafePaths(t *testing.T) {
	data := t.TempDir()
	cases := map[string]string{
		"relative":    "backups",
		"empty":       "",
		"dot":         ".",
		"inside data": filepath.Join(data, "backups"),
		"data itself": data,
	}
	if runtime.GOOS == "windows" {
		cases["drive root"] = `C:\`
	} else {
		cases["filesystem root"] = "/"
	}
	for name, p := range cases {
		if _, err := CheckDir(p, data); err == nil {
			t.Errorf("%s: %q accepted, want an error", name, p)
		}
	}
}

func TestCheckDirAcceptsAndCreatesFolder(t *testing.T) {
	data := t.TempDir()
	want := filepath.Join(t.TempDir(), "nieuw", "map")
	got, err := CheckDir(want, data)
	if err != nil {
		t.Fatalf("CheckDir: %v", err)
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if fi, err := os.Stat(got); err != nil || !fi.IsDir() {
		t.Errorf("folder not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got, ".hwlocal-schrijftest")); err == nil {
		t.Errorf("write-test file left behind")
	}
}

func TestCheckDirRefusesSymlink(t *testing.T) {
	data := t.TempDir()
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if _, err := CheckDir(filepath.Join(link, "backups"), data); err == nil {
		t.Errorf("path through a symlink accepted")
	}
}

func TestSetFolderKeepsOldFolderOnFailure(t *testing.T) {
	data := t.TempDir()
	old := filepath.Join(t.TempDir(), "oud")
	s := &Service{DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: old, Source: SourceUser}
	if _, err := s.SetFolder(context.Background(), "relatief"); err == nil {
		t.Fatal("relative path accepted")
	}
	if dir, source := s.Current(); dir != old || source != SourceUser {
		t.Errorf("after failed change: dir %q source %q, want %q %q", dir, source, old, SourceUser)
	}
}

func TestSetFolderRefusedWhenLocked(t *testing.T) {
	data := t.TempDir()
	s := &Service{DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: "D:\\x", Source: SourceOverride, Locked: true}
	if _, err := s.SetFolder(context.Background(), t.TempDir()); err != ErrLocked {
		t.Errorf("err = %v, want ErrLocked", err)
	}
	if dir, _ := s.Current(); dir != "D:\\x" {
		t.Errorf("locked folder changed to %q", dir)
	}
}

func TestSetFolderRefusedDuringBackup(t *testing.T) {
	data := t.TempDir()
	s := &Service{DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: filepath.Join(data, "backups"), Source: SourceDefault}
	s.run.Lock() // a backup is running
	_, err := s.SetFolder(context.Background(), t.TempDir())
	s.run.Unlock()
	if err != ErrBusy {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if dir, _ := s.Current(); dir != filepath.Join(data, "backups") {
		t.Errorf("folder changed during a backup to %q", dir)
	}
}

func TestSetFolderDefaultResetsSource(t *testing.T) {
	data := t.TempDir()
	def := filepath.Join(data, "backups")
	s := &Service{DataDir: data, DefaultDir: def, Dir: t.TempDir(), Source: SourceUser}
	if _, err := s.SetFolder(context.Background(), ""); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if dir, source := s.Current(); dir != def || source != SourceDefault {
		t.Errorf("after reset: dir %q source %q, want %q %q", dir, source, def, SourceDefault)
	}
}

func TestProbeNeverTouchesExistingFiles(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, ".hwlocal-schrijftest")
	if err := os.WriteFile(existing, []byte("van de gebruiker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckDir(dir, ""); err != nil {
		t.Fatalf("CheckDir: %v", err)
	}
	got, err := os.ReadFile(existing)
	if err != nil || string(got) != "van de gebruiker" {
		t.Fatalf("existing file changed or removed: %q %v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("probe left files behind: %d entries", len(entries))
	}
}

func TestSetFolderSavesNormalizedPath(t *testing.T) {
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Service{Store: st, DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: filepath.Join(data, "backups")}
	raw := filepath.Join(t.TempDir(), "x", "..", "y")
	got, err := s.SetFolder(context.Background(), "  "+raw+"  ")
	if err != nil {
		t.Fatalf("SetFolder: %v", err)
	}
	saved, _ := st.Setting(context.Background(), SettingKey)
	if saved != got || strings.Contains(saved, "..") || saved != filepath.Clean(raw) {
		t.Errorf("saved %q, want normalized %q", saved, filepath.Clean(raw))
	}
}

func TestSetFolderDropsLastAttempt(t *testing.T) {
	data := t.TempDir()
	s := &Service{DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: filepath.Join(data, "backups"),
		last: &Result{Error: "oude map: nas weg"}}
	if _, err := s.SetFolder(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Last != nil {
		t.Errorf("status still carries the attempt of the old folder: %+v", st.Last)
	}
}

func TestMakeRefusesLinkPlacedAfterValidation(t *testing.T) {
	data := t.TempDir()
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "map")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	s := &Service{DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: link, Keep: 3}
	if _, err := s.Make(context.Background()); err == nil {
		t.Fatal("backup written through a symlink")
	}
	if entries, _ := os.ReadDir(real); len(entries) != 0 {
		t.Errorf("symlink target was written to: %d entries", len(entries))
	}
}

// A Windows junction (no admin rights needed) must be refused like a symlink.
func TestCheckDirRefusesJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are a Windows feature")
	}
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "koppeling")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, real).CombinedOutput(); err != nil {
		t.Skipf("mklink /J not available: %v %s", err, out)
	}
	if _, err := CheckDir(filepath.Join(link, "backups"), ""); err == nil {
		t.Errorf("path through a junction accepted")
	}
	if entries, _ := os.ReadDir(real); len(entries) != 0 {
		t.Errorf("junction target was written to")
	}
}
