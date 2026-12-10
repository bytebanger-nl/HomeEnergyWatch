package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Where the backup folder comes from (Status.Source).
const (
	SourceDefault  = "default"  // <data dir>/backups
	SourceUser     = "user"     // chosen in the PWA, kept in the database
	SourceOverride = "override" // HWLOCAL_BACKUP_DIR or -backup-dir: the PWA cannot change it
)

// SettingKey is the setting that keeps the folder chosen in the PWA. The
// empty value means the default folder.
const SettingKey = "backup_dir"

// ErrBusy means a backup is running; the folder can be changed when it is done.
var ErrBusy = errors.New("er loopt nu een back-up; probeer het zo opnieuw")

// CheckDir validates a folder chosen for the backups, on the server, for the
// identity this process runs as: absolute, not a drive root, not inside the
// data directory, no symlink or junction on its path, and writable (created
// when missing). It returns the cleaned path.
func CheckDir(dir, dataDir string) (string, error) {
	p := filepath.Clean(strings.TrimSpace(dir))
	if p == "." || !filepath.IsAbs(p) {
		return "", errors.New(`het pad moet absoluut zijn, bijvoorbeeld D:\Back-ups of \\NAS\hwlocal`)
	}
	if filepath.Dir(p) == p {
		return "", errors.New("de hoofdmap van een schijf kan niet; kies een submap")
	}
	// dataDir "" skips the check: the default folder lies inside the data dir.
	if dataDir != "" {
		data, err := filepath.Abs(dataDir)
		if err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(data, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			// rel "." (the data dir itself) or a path below it
			return "", errors.New("de back-upmap mag niet binnen de datamap liggen")
		}
	}
	if err := noLinks(p); err != nil {
		return "", err
	}
	if err := os.MkdirAll(p, 0o700); err != nil {
		return "", fmt.Errorf("map niet aan te maken of niet bereikbaar: %w", err)
	}
	if err := probeWrite(p); err != nil {
		return "", err
	}
	return p, nil
}

// probeWrite tests that the service can write in dir. It creates a new,
// uniquely named file (O_EXCL, so an existing file is never overwritten) and
// removes it again. A failure to remove it is reported: a leftover test file
// would otherwise sit in the backup folder unnoticed.
func probeWrite(dir string) error {
	f, err := os.CreateTemp(dir, ".hwlocal-schrijftest-*")
	if err != nil {
		return fmt.Errorf("geen schrijfrechten voor de service in deze map: %w", err)
	}
	name := f.Name()
	_, werr := f.Write([]byte("ok"))
	cerr := f.Close()
	rerr := os.Remove(name)
	switch {
	case werr != nil:
		return fmt.Errorf("schrijven in de map mislukt: %w", werr)
	case cerr != nil:
		return fmt.Errorf("het testbestand sluiten mislukt: %w", cerr)
	case rerr != nil:
		return fmt.Errorf("het testbestand %s kon niet worden verwijderd: %w", filepath.Base(name), rerr)
	}
	return nil
}

// noLinks refuses a path that goes through a symlink or junction, so a
// backup cannot land somewhere else than the folder the user looked at. Parts
// that do not exist yet are fine.
func noLinks(p string) error {
	vol := filepath.VolumeName(p)
	cur := vol + string(filepath.Separator)
	rest := strings.TrimPrefix(p, cur)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return fmt.Errorf("%s is een koppeling (symlink of junction); kies de echte map", cur)
		}
	}
	return nil
}

// Current returns the folder in use and where it comes from.
func (s *Service) Current() (dir, source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Dir, s.Source
}

// ErrLocked means the folder is set by HWLOCAL_BACKUP_DIR or -backup-dir and
// the PWA cannot change it.
var ErrLocked = errors.New("de back-upmap is vastgezet door HWLOCAL_BACKUP_DIR of -backup-dir; wijzig die instelling en herstart de gateway")

// SetFolder changes the folder for the backups. An empty dir means the
// default folder. The new folder is validated with CheckDir first; only the
// normalized path is saved and applied, so a failed change keeps the old
// working configuration. The latest attempt is dropped with the old folder,
// so the status never mixes the two. A backup that is running is never raced:
// the change is refused with ErrBusy. The caller must have checked that the
// request comes from a logged-in user (see the server's handler).
func (s *Service) SetFolder(ctx context.Context, dir string) (string, error) {
	if s.Locked {
		return "", ErrLocked
	}
	if !s.run.TryLock() {
		return "", ErrBusy
	}
	defer s.run.Unlock()
	source, value, target := SourceDefault, "", s.DefaultDir
	guard := s.DataDir
	if strings.TrimSpace(dir) != "" {
		source, target = SourceUser, dir
	} else {
		guard = "" // the default folder is inside the data dir on purpose
	}
	checked, err := CheckDir(target, guard)
	if err != nil {
		return "", err
	}
	if source == SourceUser {
		value = checked // the normalized path, never the raw input
	}
	if s.Store != nil {
		if err := s.Store.SaveSetting(ctx, SettingKey, value); err != nil {
			return "", fmt.Errorf("instelling niet opgeslagen: %w", err)
		}
	}
	s.mu.Lock()
	s.Dir, s.Source, s.last = checked, source, nil
	s.mu.Unlock()
	s.signal()
	return checked, nil
}

// changedCh is signalled when the folder changes, so the scheduler re-plans
// (a gateway that had no folder starts making backups as soon as one is set).
func (s *Service) changedCh() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{}, 1)
	}
	return s.changed
}

func (s *Service) signal() {
	select {
	case s.changedCh() <- struct{}{}:
	default:
	}
}
