package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ops"
)

func WithUpdateConfig(cfg ops.UpdateConfig) Option {
	return func(o *serverOptions) { o.updateConfig = &cfg }
}

func (s *Server) registerUpdateRoutes() {
	s.mux.HandleFunc("GET /api/v1/admin/ops/update/status", s.requireAdmin(s.handleUpdateStatus))
	s.mux.HandleFunc("GET /api/v1/admin/ops/update/job", s.requireAdmin(s.handleUpdateJob))
	s.mux.HandleFunc("POST /api/v1/admin/ops/update/apply", s.requireAdmin(s.handleUpdateApply))
	s.mux.HandleFunc("POST /api/v1/admin/ops/update/rollback", s.requireAdmin(s.handleUpdateRollback))
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.updater.Status(r.Context(), r.URL.Query().Get("refresh") == "1"))
}

func (s *Server) handleUpdateJob(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	job := s.updater.Job(r.Context())
	if job.ID == "" {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	var input struct {
		TargetVersion string `json:"target_version"`
		TOTPCode      string `json:"totp_code"`
		SkipBackup    bool   `json:"skip_backup"`
	}
	if err := decodeStrictJSONBody(w, r, &input, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid upgrade payload", "")
		return
	}
	if !s.authorizeUpdate(w, r, input.TOTPCode, "ops.upgrade.started") {
		return
	}
	job, err := s.updater.Apply(r.Context(), input.TargetVersion, input.SkipBackup, func() error {
		return s.fullStore.RecordSecurityAudit(r.Context(), adminActor(r), "ops.upgrade.started", input.TargetVersion,
			map[string]bool{"skip_backup": input.SkipBackup})
	})
	s.writeUpdateStart(w, r, job, err)
}

func (s *Server) handleUpdateRollback(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	var input struct {
		TOTPCode string `json:"totp_code"`
	}
	if r.ContentLength != 0 {
		if err := decodeStrictJSONBody(w, r, &input, 4096); err != nil {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid rollback payload", "")
			return
		}
	}
	if !s.authorizeUpdate(w, r, input.TOTPCode, "ops.upgrade.rollback") {
		return
	}
	job, err := s.updater.Rollback(r.Context(), func() error {
		return s.fullStore.RecordSecurityAudit(r.Context(), adminActor(r), "ops.upgrade.rollback", "relaymux.prev", nil)
	})
	s.writeUpdateStart(w, r, job, err)
}

func (s *Server) authorizeUpdate(w http.ResponseWriter, r *http.Request, code, action string) bool {
	if err := s.auth.VerifyUserTOTPCode(r.Context(), sessionUser(r.Context()).ID, code); err != nil {
		s.writeTOTPActionError(w, r, adminActor(r), action, err)
		return false
	}
	return true
}

func (s *Server) writeUpdateStart(w http.ResponseWriter, r *http.Request, job ops.UpdateJob, err error) {
	if err == nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusAccepted, job)
		return
	}
	switch {
	case errors.Is(err, domain.ErrUnsupportedAction):
		writeProtocolError(w, "", http.StatusConflict, "upgrade_unavailable", "operation unavailable in this deployment", "")
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		writeProtocolError(w, "", http.StatusServiceUnavailable, "release_unavailable", "release source unavailable", "")
	default:
		if !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrInvalidConfig) && !errors.Is(err, domain.ErrNotFound) {
			s.logger.ErrorContext(r.Context(), "could not start update operation", "error_type", fmt.Sprintf("%T", err))
		}
		writeDomainError(w, "", err, "")
	}
}
