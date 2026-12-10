package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/auth"
	"github.com/bytebanger-nl/homeenergywatch/internal/backup"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// backupDirServer is a gateway with a backup service and an auth file.
func backupDirServer(t *testing.T, locked bool) (http.Handler, *backup.Service, *auth.Auth, string) {
	t.Helper()
	s := newServer(t)
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, backup.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	svc := &backup.Service{Store: st, DataDir: data, DefaultDir: filepath.Join(data, "backups"), Dir: filepath.Join(data, "backups"),
		Source: backup.SourceDefault, Locked: locked, Keep: 3, At: 3 * time.Hour, Loc: time.UTC}
	if locked {
		svc.Source = backup.SourceOverride
	}
	s.Backups = svc
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.Auth = a
	return s.Handler(), svc, a, data
}

func putDir(h http.Handler, remote, cookie, dir string) *httptest.ResponseRecorder {
	hdr := map[string]string{"Content-Type": "application/json"}
	if cookie != "" {
		hdr["Cookie"] = cookie
	}
	return do(h, "PUT", "/api/settings/backup/dir", remote, `{"dir":`+jsonString(dir)+`}`, hdr)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Without a password (login is optional) the folder can be changed from the LAN.
func TestBackupDirWithoutPassword(t *testing.T) {
	h, svc, _, _ := backupDirServer(t, false)
	target := filepath.Join(t.TempDir(), "nieuw")
	if w := putDir(h, lan, "", target); w.Code != http.StatusOK {
		t.Fatalf("no password, LAN: %d %s", w.Code, w.Body)
	}
	if dir, _ := svc.Current(); dir != target {
		t.Fatalf("folder not changed: %q", dir)
	}
}

func TestBackupBrowseListsFoldersOnly(t *testing.T) {
	h, _, _, _ := backupDirServer(t, false)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bestand.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := do(h, "GET", "/api/settings/backup/browse?path="+url.QueryEscape(root), lan, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("browse: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Backups") || strings.Contains(body, "bestand.txt") {
		t.Fatalf("expected only the folder: %s", body)
	}
	if w := do(h, "GET", "/api/settings/backup/browse?path="+url.QueryEscape(filepath.Join(root, "bestaat-niet")), lan, "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("missing folder: %d", w.Code)
	}
	if w := do(h, "GET", "/api/settings/backup/browse?path=relatief", lan, "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("relative path: %d", w.Code)
	}
}

func TestBackupDirAuthAndScope(t *testing.T) {
	h, svc, a, _ := backupDirServer(t, false)
	w := do(h, "PUT", "/api/auth/password", lan, `{"password":"geheim wachtwoord"}`, nil)
	cookie := sessionCookieOf(t, w.Header())
	target := filepath.Join(t.TempDir(), "nieuw")

	// no login: refused by requireLogin
	if w := putDir(h, lan, "", target); w.Code != http.StatusUnauthorized {
		t.Fatalf("no login: %d", w.Code)
	}
	// a logged-in browser from outside the LAN: refused
	if w := putDir(h, "8.8.8.8:5000", cookie, target); w.Code != http.StatusForbidden {
		t.Fatalf("outside LAN: %d", w.Code)
	}
	// a read-only token may not change it
	readTok, _, err := a.NewToken("lees", auth.ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	if w := do(h, "PUT", "/api/settings/backup/dir", lan, `{"dir":`+jsonString(target)+`}`, map[string]string{"Authorization": "Bearer " + readTok}); w.Code != http.StatusForbidden {
		t.Fatalf("read token: %d %s", w.Code, w.Body)
	}
	if dir, _ := svc.Current(); dir == target {
		t.Fatal("folder changed by refused requests")
	}
	// a logged-in session may
	if w := putDir(h, lan, cookie, target); w.Code != http.StatusOK {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	if dir, source := svc.Current(); dir != target || source != backup.SourceUser {
		t.Fatalf("after change: %q %q", dir, source)
	}
}

func TestBackupDirRejectsBadInput(t *testing.T) {
	h, svc, _, _ := backupDirServer(t, false)
	w := do(h, "PUT", "/api/auth/password", lan, `{"password":"geheim wachtwoord"}`, nil)
	cookie := sessionCookieOf(t, w.Header())
	before, _ := svc.Current()
	for name, dir := range map[string]string{"relatief": "backups", "datamap zelf": filepath.Dir(before)} {
		if w := putDir(h, lan, cookie, dir); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if dir, _ := svc.Current(); dir != before {
		t.Fatalf("rejected change still changed the folder: %q", dir)
	}
}

func TestBackupDirLockedIsConflict(t *testing.T) {
	h, _, _, _ := backupDirServer(t, true)
	w := do(h, "PUT", "/api/auth/password", lan, `{"password":"geheim wachtwoord"}`, nil)
	cookie := sessionCookieOf(t, w.Header())
	if w := putDir(h, lan, cookie, t.TempDir()); w.Code != http.StatusConflict {
		t.Fatalf("locked: %d %s", w.Code, w.Body)
	}
}
