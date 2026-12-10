package server

import (
	"errors"
	"net/http"

	"github.com/bytebanger-nl/homeenergywatch/internal/backup"
)

// getBackups returns the backup settings, the latest attempt and the
// backups. The backups themselves are never served: they hold secret.key
// and every password.
func (s *Server) getBackups(w http.ResponseWriter, r *http.Request) {
	if s.Backups == nil {
		writeJSON(w, http.StatusOK, backup.Status{Backups: []backup.Info{}})
		return
	}
	writeJSON(w, http.StatusOK, s.backupView())
}

// browseBackupDir lists the folders on the gateway for the folder picker
// (?path=...; no path gives the drives or "/"). Only folder names are returned.
func (s *Server) browseBackupDir(w http.ResponseWriter, r *http.Request) {
	list, err := backup.Browse(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) backupView() backup.Status {
	return s.Backups.Status()
}

// makeBackup makes a backup now.
func (s *Server) makeBackup(w http.ResponseWriter, r *http.Request) {
	if !s.Backups.Enabled() {
		writeError(w, http.StatusConflict, "back-ups staan uit (HWLOCAL_BACKUP_DIR=off)")
		return
	}
	if _, err := s.Backups.Make(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.Backups.Status())
}

// setBackupDir changes the folder for the backups. An empty dir resets it to
// the default. The folder is checked on the server (see backup.CheckDir); a
// failure keeps the working configuration.
func (s *Server) setBackupDir(w http.ResponseWriter, r *http.Request) {
	if s.Backups == nil {
		writeError(w, http.StatusConflict, "back-ups zijn niet ingeschakeld op deze gateway")
		return
	}
	// requireLogin runs before this handler: a read token cannot reach a PUT,
	// and with a password set a logged-in session is needed. Without a
	// password the folder can be changed from the LAN (CSRF and Host checks still apply).
	var in struct {
		Dir string `json:"dir"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if _, err := s.Backups.SetFolder(r.Context(), in.Dir); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, backup.ErrBusy) || errors.Is(err, backup.ErrLocked) {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.backupView())
}
