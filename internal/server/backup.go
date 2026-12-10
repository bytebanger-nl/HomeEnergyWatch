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
		writeJSON(w, http.StatusOK, backupView{Status: backup.Status{Backups: []backup.Info{}}})
		return
	}
	writeJSON(w, http.StatusOK, s.backupView())
}

// backupView is the backup status plus whether the folder can be changed
// here (it needs a password, see setBackupDir).
type backupView struct {
	backup.Status
	FolderNeedsPassword bool `json:"folder_needs_password"`
}

func (s *Server) backupView() backupView {
	return backupView{Status: s.Backups.Status(), FolderNeedsPassword: !s.Auth.Enabled()}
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
	// A backup holds the database, secret.key and every password: moving it is
	// a security decision. LAN and CSRF protection are not enough, so the change
	// needs a password, and requireLogin (which runs before this handler) has
	// then already checked a logged-in session or a control token. A read
	// token cannot reach a PUT at all.
	if !s.Auth.Enabled() {
		writeError(w, http.StatusForbidden, "stel eerst een wachtwoord in (Instellingen → Beveiliging); de back-upmap wijzigen vereist inloggen")
		return
	}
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
