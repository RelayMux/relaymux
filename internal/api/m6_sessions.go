package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) registerM6SessionRoutes() {
	s.mux.HandleFunc("GET /api/v1/portal/sessions", s.requirePortal(s.handleSessionList))
	s.mux.HandleFunc("DELETE /api/v1/portal/sessions/{id}", s.requirePortal(s.handleSessionDelete))
	s.mux.HandleFunc("POST /api/v1/portal/sessions/revoke-others", s.requirePortal(s.handleSessionRevokeOthers))

	s.mux.HandleFunc("GET /api/v1/admin/auth/sessions", s.requireAdmin(s.handleSessionList))
	s.mux.HandleFunc("DELETE /api/v1/admin/auth/sessions/{id}", s.requireAdmin(s.handleSessionDelete))
	s.mux.HandleFunc("POST /api/v1/admin/auth/sessions/revoke-others", s.requireAdmin(s.handleSessionRevokeOthers))
}

// sessionContext verifies the authenticated user/session pair installed by requireSession.
func sessionContext(r *http.Request) (domain.User, domain.Session, bool) {
	u := sessionUser(r.Context())
	sess := sessionFromContext(r.Context())
	if strings.TrimSpace(u.ID) == "" || strings.TrimSpace(sess.ID) == "" || sess.UserID != u.ID || strings.TrimSpace(sess.TokenHash) == "" {
		return domain.User{}, domain.Session{}, false
	}
	return u, sess, true
}

func (s *Server) handleSessionList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, current, ok := sessionContext(r)
	if !ok {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "session required", "")
		return
	}
	views, err := s.fullStore.ListActiveUserSessions(r.Context(), u.ID, time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	for i := range views {
		views[i].IsCurrent = views[i].ID == current.ID
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": views})
}

func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, current, ok := sessionContext(r)
	if !ok {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "session required", "")
		return
	}
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == current.ID {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "cannot revoke the current session; use logout instead", "")
		return
	}
	if err := s.fullStore.DeleteUserSession(r.Context(), u.ID, targetID); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSessionRevokeOthers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, current, ok := sessionContext(r)
	if !ok {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "session required", "")
		return
	}
	revoked, err := s.fullStore.DeleteUserSessionsExcept(r.Context(), u.ID, current.TokenHash)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}
