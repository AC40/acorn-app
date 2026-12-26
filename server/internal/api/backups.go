package api

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"os"
	"strconv"

	"acorn/internal/backup"
	"acorn/internal/httpx"
)

func (s *Server) backupRoutes() {
	s.device("GET /api/backups", func(w http.ResponseWriter, r *http.Request) error { return s.backupsNow(w, r, 200) })
	s.device("POST /api/backups", s.startBackup)
	s.device("PATCH /api/backups/settings", s.patchBackupSettings)
	s.device("POST /api/backups/cancel", s.cancelBackup)
	s.device("POST /api/backups/upload", s.uploadBackup)
	s.device("DELETE /api/backups/{id}", s.deleteBackup)
	s.device("POST /api/backups/{id}/download", s.downloadBackup)
	s.device("POST /api/backups/{id}/unlock", s.unlockBackup)
	s.device("POST /api/backups/{id}/restore", s.restoreBackup)
	s.device("GET /api/storage", s.getStorage)
	s.device("PATCH /api/backups/offsite", s.patchOffsite)
	s.device("POST /api/backups/offsite/test", s.testOffsite)
	s.device("POST /api/backups/offsite/copy", s.copyOffsite)
	s.device("GET /api/backups/offsite/files", s.listCopies)
	s.device("POST /api/backups/offsite/files/{name}/fetch", s.fetchCopy)
}

func (s *Server) startBackup(w http.ResponseWriter, r *http.Request) error {
	if err := s.Backups.Start(r.Context()); err != nil {
		return err
	}
	return s.backupsNow(w, r, 202)
}

func (s *Server) backupsNow(w http.ResponseWriter, r *http.Request, status int) error {
	o, err := s.Backups.Overview(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, status, o)
	return nil
}

func (s *Server) patchBackupSettings(w http.ResponseWriter, r *http.Request) error {
	in, err := s.Backups.Settings(r.Context())
	if err != nil {
		return err
	}
	if err := decode(r, &in); err != nil { // fields that are not sent stay
		return err
	}
	if err := s.Backups.SetSettings(r.Context(), in); err != nil {
		return err
	}
	return s.backupsNow(w, r, 200)
}

func (s *Server) cancelBackup(w http.ResponseWriter, r *http.Request) error {
	if !s.Backups.Cancel() {
		return httpx.Err(409, "nothing_to_cancel", "There is nothing to cancel.", "It may have ended already.")
	}
	httpx.Write(w, 200, map[string]bool{"ok": true})
	return nil
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) error {
	if err := s.Backups.Delete(r.PathValue("id")); err != nil {
		return err
	}
	return s.backupsNow(w, r, 200)
}

// downloadBackup is a POST so that the password never stands in an address.
func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := backup.CheckPassword(in.Password); err != nil {
		return err
	}
	id := r.PathValue("id")
	p, err := s.Backups.Path(id)
	if err != nil {
		return err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return backup.ErrNotFound
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "Acorn " + id + ".acornbackup"}))
	h.Set("Cache-Control", "no-store")
	if in.Password == "" {
		h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	} else {
		h.Set("X-Acorn-Size", strconv.FormatInt(fi.Size(), 10)) // about, for the progress
	}
	if err := s.Backups.Send(w, id, in.Password); err != nil {
		s.Log.Warn("api: a backup download broke off", "id", id, "err", err)
		panic(http.ErrAbortHandler) // the client must not take half a file for a whole one
	}
	return nil
}

// cancelledErr has words for a request whose job was cancelled on the backup page.
func cancelledErr(err error) error {
	if errors.Is(err, context.Canceled) {
		return httpx.Err(409, "not_possible", "This was cancelled.", "Nothing was changed.")
	}
	return err
}

func (s *Server) uploadBackup(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Backups.Upload(r.Context(), r.Body)
	if err != nil {
		return cancelledErr(err)
	}
	httpx.Write(w, 201, b)
	return nil
}

func (s *Server) unlockBackup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Backups.Unlock(r.Context(), r.PathValue("id"), in.Password)
	if err != nil {
		return cancelledErr(err)
	}
	httpx.Write(w, 200, b)
	return nil
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !in.Confirm {
		return httpx.Err(400, "not_confirmed", "A restore replaces everything on the server.", "Send confirm: true.")
	}
	if err := s.Backups.Restore(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	return s.backupsNow(w, r, 202)
}

func (s *Server) getStorage(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Backups.ReadStorage()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return notFoundErr("data folder")
		}
		return err
	}
	httpx.Write(w, 200, st)
	return nil
}
