package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/backup"
	"github.com/bytebanger-nl/homeenergywatch/internal/store"
)

// The folder priority: the start setting (flag or environment) wins and is
// locked, then the folder saved in the PWA, then <data dir>/backups.
func TestBackupFolderPriorityAcrossRestart(t *testing.T) {
	data := t.TempDir()
	dbPath := filepath.Join(data, backup.DBFile)
	cfg := config{backupTime: "03:30", backupKeep: 3}
	log := slog.Default()
	chosen := filepath.Join(t.TempDir(), "nas-map")

	open := func() *store.Store {
		st, err := store.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	// first start: no setting, default folder
	st := open()
	svc, err := newBackups(cfg, data, st, time.UTC, log, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dir, source := svc.Current(); dir != filepath.Join(data, "backups") || source != backup.SourceDefault || svc.Locked {
		t.Fatalf("default: %q %q locked=%v", dir, source, svc.Locked)
	}

	// the user chooses a folder in the PWA
	if _, err := svc.SetFolder(context.Background(), chosen); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// restart: the saved folder is used
	st = open()
	svc, err = newBackups(cfg, data, st, time.UTC, log, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dir, source := svc.Current(); dir != chosen || source != backup.SourceUser || svc.Locked {
		t.Fatalf("after restart: %q %q locked=%v", dir, source, svc.Locked)
	}
	st.Close()

	// a start setting overrides the saved folder and locks it
	override := filepath.Join(t.TempDir(), "vast")
	cfg.backupDir = override
	st = open()
	svc, err = newBackups(cfg, data, st, time.UTC, log, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dir, source := svc.Current(); dir != override || source != backup.SourceOverride || !svc.Locked {
		t.Fatalf("override: %q %q locked=%v", dir, source, svc.Locked)
	}
	if _, err := svc.SetFolder(context.Background(), chosen); err != backup.ErrLocked {
		t.Errorf("locked folder changed: %v", err)
	}
	st.Close()

	// off in the start setting: backups off, the PWA cannot turn them on
	cfg.backupDir = "off"
	st = open()
	defer st.Close()
	svc, err = newBackups(cfg, data, st, time.UTC, log, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if svc.Enabled() || !svc.Locked {
		t.Errorf("off: enabled=%v locked=%v", svc.Enabled(), svc.Locked)
	}
}

// A read error of the saved folder is a startup error. It must not fall back
// silently to <data dir>/backups, which would send backups to a folder the
// user did not choose.
func TestBackupFolderReadErrorFailsStartup(t *testing.T) {
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, backup.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	st.Close() // every read now fails
	cfg := config{backupTime: "03:30", backupKeep: 3}
	svc, err := newBackups(cfg, data, st, time.UTC, slog.Default(), nil, nil)
	if err == nil {
		t.Fatalf("read error ignored; backups go to %q", svc.Dir)
	}
}
