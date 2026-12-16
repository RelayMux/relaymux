package api

import (
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) handleAdminListTasks(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	items, err := s.fullStore.ListAsyncTasks(r.Context(), userID, status, limit)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCancelTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.multimodal.Cancel(r.Context(), r.PathValue("id"), "", true)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, task)
}
