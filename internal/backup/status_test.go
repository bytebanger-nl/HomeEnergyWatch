package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeBackup puts a backup file named like one the service makes into dir.
func writeBackup(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A status response must describe one folder: the folder, the source and the
// list of backups come from the same configuration, even when the folder is
// changed while the response is being built.
func TestStatusSeesOneFolderWhenFolderChanges(t *testing.T) {
	data := t.TempDir()
	oldDir := filepath.Join(data, "backups")
	newDir := filepath.Join(t.TempDir(), "nieuw")
	const oldFile = "hwlocal-backup-20261201-0330.zip"
	const newFile = "hwlocal-backup-20261202-0330.zip"
	writeBackup(t, oldDir, oldFile)
	writeBackup(t, newDir, newFile)

	s := &Service{DataDir: data, DefaultDir: oldDir, Dir: oldDir, Source: SourceDefault, Keep: 3, At: 3 * time.Hour, Loc: time.UTC}
	s.afterSnapshot = func() {
		// the folder changes between the snapshot and the listing
		s.afterSnapshot = nil
		if _, err := s.SetFolder(context.Background(), newDir); err != nil {
			t.Errorf("SetFolder in the middle of a status: %v", err)
		}
	}
	st := s.Status()
	if st.Dir != oldDir || st.Source != SourceDefault {
		t.Fatalf("status mixes configurations: dir %q source %q", st.Dir, st.Source)
	}
	if len(st.Backups) != 1 || st.Backups[0].File != oldFile {
		t.Fatalf("file list does not belong to the folder in the status: %+v", st.Backups)
	}
	// the next status shows the new folder consistently
	if st := s.Status(); st.Dir != newDir || st.Source != SourceUser || len(st.Backups) != 1 || st.Backups[0].File != newFile {
		t.Fatalf("after the change: %+v", st)
	}
}

// A slow listing (a NAS that does not answer) must not block a folder change
// or a backup. Both finish while the status is still waiting for the listing.
func TestSlowStatusDoesNotBlockOtherActivity(t *testing.T) {
	data := t.TempDir()
	oldDir := filepath.Join(data, "backups")
	newDir := filepath.Join(t.TempDir(), "nieuw")
	s := &Service{DataDir: data, DefaultDir: oldDir, Dir: oldDir, Source: SourceDefault, Keep: 3, At: 3 * time.Hour, Loc: time.UTC}

	entered := make(chan struct{})
	release := make(chan struct{})
	s.afterSnapshot = func() {
		s.afterSnapshot = nil
		close(entered)
		<-release // the listing is stuck
	}
	statusDone := make(chan Status, 1)
	go func() { statusDone <- s.Status() }()
	<-entered

	changed := make(chan error, 1)
	go func() {
		_, err := s.SetFolder(context.Background(), newDir)
		changed <- err
	}()
	select {
	case err := <-changed:
		if err != nil {
			t.Fatalf("SetFolder: %v", err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("folder change blocked by a status that waits for the folder")
	}

	close(release)
	st := <-statusDone
	if st.Dir != oldDir {
		t.Errorf("the waiting status returned the new folder: %q", st.Dir)
	}
	if dir, _ := s.Current(); dir != newDir {
		t.Errorf("folder after the change: %q", dir)
	}
}
