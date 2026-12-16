package api

import (
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) handleAdminListBackups(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	runs, err := s.fullStore.ListBackupRuns(r.Context(), limit)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": runs})
}

func (s *Server) handleAdminRunBackup(w http.ResponseWriter, r *http.Request) {
	run, err := s.backup.RunBackup(r.Context(), "manual")
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, run)
}
