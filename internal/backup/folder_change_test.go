package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// folderService is a service on an isolated data dir with a clock the test
// moves by hand. The old folder holds backups that must survive a change.
func folderService(t *testing.T, now *time.Time) (*Service, string, string) {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	write(t, filepath.Join(data, "secret.key"), "key")
	write(t, filepath.Join(data, "auth.json"), "{}")
	oldDir := filepath.Join(data, "backups")
	s := &Service{Store: st, DataDir: data, DefaultDir: oldDir, Dir: oldDir, Source: SourceDefault,
		Keep: 2, At: 3*time.Hour + 30*time.Minute, Loc: time.UTC, Version: "test",
		now: func() time.Time { return *now }}
	return s, oldDir, filepath.Join(t.TempDir(), "nieuwe-map")
}

// Retention after a folder change: only the new folder is pruned; the backups
// in the old folder stay exactly as they were.
func TestRetentionOnlyInNewFolderAfterChange(t *testing.T) {
	now := time.Date(2026, 11, 17, 3, 30, 0, 0, time.UTC)
	s, oldDir, newDir := folderService(t, &now)
	oldFiles := []string{
		"hwlocal-backup-20261110-0330.zip",
		"hwlocal-backup-20261111-0330.zip",
		"hwlocal-backup-20261112-0330.zip",
	}
	for _, f := range oldFiles {
		write(t, filepath.Join(oldDir, f), "oud: "+f)
	}

	if _, err := s.SetFolder(context.Background(), newDir); err != nil {
		t.Fatalf("SetFolder: %v", err)
	}
	for _, day := range []int{18, 19, 20} {
		now = time.Date(2026, 11, day, 3, 30, 0, 0, time.UTC)
		if _, err := s.Make(context.Background()); err != nil {
			t.Fatalf("Make on %d: %v", day, err)
		}
	}

	// the new folder keeps only the two newest
	got, err := listDir(newDir, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].At.Day() != 20 || got[1].At.Day() != 19 {
		t.Fatalf("new folder after retention: %+v", got)
	}
	// the old folder is untouched: same three files, same content
	for _, f := range oldFiles {
		b, err := os.ReadFile(filepath.Join(oldDir, f))
		if err != nil || string(b) != "oud: "+f {
			t.Errorf("old backup %s changed or removed: %q %v", f, b, err)
		}
	}
	entries, _ := os.ReadDir(oldDir)
	if len(entries) != len(oldFiles) {
		t.Errorf("old folder has %d entries, want %d", len(entries), len(oldFiles))
	}
}

// The scheduler follows a folder change: after the change the next automatic
// backup is planned and written to the new folder, not the old one.
func TestSchedulerWritesToNewFolderAfterChange(t *testing.T) {
	// the scheduler waits with time.Until, so the clock starts at the real now
	now := time.Now().UTC().Truncate(time.Hour)
	s, oldDir, newDir := folderService(t, &now)
	s.Dir, s.Source = "", SourceDefault // start with backups off

	planned := make(chan time.Duration, 8)
	fire := make(chan time.Time)
	s.after = func(d time.Duration) <-chan time.Time {
		planned <- d
		return fire
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()

	// off: nothing is planned yet
	select {
	case d := <-planned:
		t.Fatalf("planned %v while backups are off", d)
	case <-time.After(50 * time.Millisecond):
	}

	// the change makes the scheduler plan
	if _, err := s.SetFolder(context.Background(), newDir); err != nil {
		t.Fatalf("SetFolder: %v", err)
	}
	select {
	case d := <-planned:
		if d <= 0 || d > 24*time.Hour {
			t.Fatalf("planned %v, want a wait within a day", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not re-plan after the folder change")
	}

	// the planned time comes: the backup goes to the new folder
	now = now.Add(24 * time.Hour)
	fire <- now
	select {
	case <-planned: // Run planned again, so the backup has been made
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not run the backup")
	}
	cancel()
	<-done

	if got, _ := listDir(newDir, time.UTC); len(got) != 1 {
		t.Errorf("new folder has %d backups, want 1", len(got))
	}
	if got, _ := listDir(oldDir, time.UTC); len(got) != 0 {
		t.Errorf("old folder received a backup: %d", len(got))
	}
}
