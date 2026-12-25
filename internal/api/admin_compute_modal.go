package api

import (
	"errors"
	"net/http"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) handleModalReadiness(w http.ResponseWriter, r *http.Request) {
	reply, err := s.compute.CheckModalLauncherReadiness(r.Context(), s.version)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "status": "unavailable", "error_category": "launcher", "error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) handleModalDiscovery(w http.ResponseWriter, r *http.Request) {
	var input compute.ConnectionDiscoveryInput
	if !decodeConnectionDiscoveryInput(w, r, &input) {
		return
	}
	result, err := s.compute.DiscoverModalTarget(r.Context(), input)
	if err != nil {
		writeModalControlError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleModalSecrets(w http.ResponseWriter, r *http.Request) {
	var input compute.ConnectionDiscoveryInput
	if !decodeConnectionDiscoveryInput(w, r, &input) {
		return
	}
	names, err := s.compute.ListModalSecrets(r.Context(), input)
	if err != nil {
		writeModalControlError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret_names": names})
}

func decodeConnectionDiscoveryInput(w http.ResponseWriter, r *http.Request, input *compute.ConnectionDiscoveryInput) bool {
	if err := decodeJSONBody(r, input); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid Modal connection payload", "")
		return false
	}
	return true
}

func writeModalControlError(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrConflict) {
		writeDomainError(w, "", err, "")
		return
	}
	category := compute.ControlErrorCategory(err)
	message := "Modal control plane query failed"
	if category != "unknown" {
		message = err.Error()
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": message, "error_category": category})
}

func writeVerificationRequestError(w http.ResponseWriter, err error) {
	category := verificationCategory(compute.ControlErrorCategory(err))
	status, code, message := http.StatusInternalServerError, "internal_error", "internal gateway error"
	switch {
	case errors.Is(err, domain.ErrComputeDisabled):
		status, code, message = http.StatusServiceUnavailable, "compute_disabled", err.Error()
		category = "launcher"
	case errors.Is(err, domain.ErrEgressBlocked):
		status, code, message = http.StatusServiceUnavailable, "egress_proxy_blocked", err.Error()
	case errors.Is(err, domain.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", err.Error()
	case errors.Is(err, domain.ErrInvalidConfig):
		status, code, message = http.StatusBadRequest, "invalid_request", err.Error()
	case errors.Is(err, domain.ErrUnsupportedAction):
		status, code, message = http.StatusNotImplemented, "unsupported_action", err.Error()
	case category != "unknown":
		status, code, message = http.StatusBadGateway, "compute_verify_failed", err.Error()
	}
	writeJSON(w, status, map[string]any{
		"error":          map[string]string{"type": code, "code": code, "message": message, "request_id": ""},
		"error_category": category,
	})
}

func verificationCategory(category string) string {
	if category == "environment" {
		return "target_environment"
	}
	return category
}
