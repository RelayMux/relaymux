package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) handleAdminListTasks(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	filter, errMsg := parseAsyncTaskFilter(r, limit)
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	items, err := s.fullStore.ListAsyncTasksFiltered(r.Context(), filter, time.Now().UTC())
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
