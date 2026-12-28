package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) registerM8ComputeRoutes() {
	s.registerWorkloads()
	s.mux.HandleFunc("GET /api/v1/admin/compute/billing", s.requireAdmin(s.handleAdminComputeBilling))
	s.mux.HandleFunc("GET /api/v1/admin/compute/connections/{id}/billing", s.requireAdmin(s.handleAdminConnectionBilling))
	s.mux.HandleFunc("POST /api/v1/admin/compute/connections/{id}/billing/sync", s.requireAdmin(s.handleAdminSyncConnectionBilling))
	s.mux.HandleFunc("GET /api/v1/admin/compute/modal/readiness", s.requireAdmin(s.handleModalReadiness))
	s.mux.HandleFunc("POST /api/v1/admin/compute/modal/discover", s.requireAdmin(s.handleModalDiscovery))
	s.mux.HandleFunc("POST /api/v1/admin/compute/modal/secrets", s.requireAdmin(s.handleModalSecrets))
	s.mux.HandleFunc("GET /api/v1/admin/compute/status", s.requireAdmin(s.handleAdminComputeStatus))
	s.mux.HandleFunc("GET /api/v1/admin/compute/connections", s.requireAdmin(s.handleAdminListComputeConnections))
	s.mux.HandleFunc("POST /api/v1/admin/compute/connections", s.requireAdmin(s.handleAdminCreateComputeConnection))
	s.mux.HandleFunc("PUT /api/v1/admin/compute/connections/{id}", s.requireAdmin(s.handleAdminUpdateComputeConnection))
	s.mux.HandleFunc("DELETE /api/v1/admin/compute/connections/{id}", s.requireAdmin(s.handleAdminDeleteComputeConnection))
	s.mux.HandleFunc("POST /api/v1/admin/compute/connections/{id}/verify", s.requireAdmin(s.handleAdminVerifyComputeConnection))

	s.mux.HandleFunc("GET /api/v1/admin/compute/artifacts", s.requireAdmin(s.handleAdminListComputeArtifacts))

	s.mux.HandleFunc("GET /api/v1/admin/compute/deployments", s.requireAdmin(s.handleAdminListComputeDeployments))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments", s.requireAdmin(s.handleAdminCreateComputeDeployment))
	s.mux.HandleFunc("GET /api/v1/admin/compute/deployments/{id}", s.requireAdmin(s.handleAdminGetComputeDeployment))
	s.mux.HandleFunc("DELETE /api/v1/admin/compute/deployments/{id}", s.requireAdmin(s.handleAdminDeleteComputeDeployment))
	s.mux.HandleFunc("PUT /api/v1/admin/compute/deployments/{id}/scaledown", s.requireAdmin(s.handleAdminSetScaledown))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/scaledown/sync", s.requireAdmin(s.handleAdminScaledownOperation(false)))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/scaledown/read", s.requireAdmin(s.handleAdminScaledownOperation(true)))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/deploy", s.requireAdmin(s.handleAdminDeployCompute))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/reconcile", s.requireAdmin(s.handleAdminReconcileCompute))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/health", s.requireAdmin(s.handleAdminHealthCompute))
	s.mux.HandleFunc("GET /api/v1/admin/compute/deployments/{id}/publish-preview", s.requireAdmin(s.handleAdminComputePublishPreview))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/publish", s.requireAdmin(s.handleAdminPublishCompute))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/withdraw", s.requireAdmin(s.handleAdminWithdrawCompute))
	s.mux.HandleFunc("POST /api/v1/admin/compute/deployments/{id}/drain-stop", s.requireAdmin(s.handleAdminDrainStopCompute))

	s.mux.HandleFunc("GET /api/v1/admin/compute/jobs", s.requireAdmin(s.handleAdminListComputeJobs))
}

func (s *Server) seedBuiltinComputeArtifacts(ctx context.Context) {
	if s.fullStore == nil {
		return
	}
	for _, art := range compute.BuiltinArtifacts() {
		saved, synced, err := s.fullStore.SyncBuiltinComputeArtifact(ctx, art)
		if err != nil {
			s.logger.Warn("seed builtin compute artifact failed", "artifact_id", art.ID, "error", err)
			continue
		}
		if synced {
			s.logger.Info("synced builtin compute artifact to current release", "artifact_id", saved.ID, "version", saved.Version, "sha256", saved.ArtifactSHA256)
		}
	}
}

func (s *Server) handleAdminComputeStatus(w http.ResponseWriter, _ *http.Request) {
	enabled := s.compute != nil && s.compute.Enabled()
	caps := []domain.ComputeCapabilities{}
	if s.compute != nil {
		caps = s.compute.Capabilities()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":      enabled,
		"capabilities": caps,
	})
}

func (s *Server) handleAdminCreateComputeConnection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name            string                   `json:"name"`
		Driver          domain.ComputeDriverType `json:"driver"`
		CredentialJSON  string                   `json:"credential_json"`
		EgressMode      domain.EgressMode        `json:"egress_mode"`
		ProxyID         *string                  `json:"proxy_id"`
		MetadataJSON    string                   `json:"metadata_json"`
		Enabled         *bool                    `json:"enabled"`
		WorkspaceID     string                   `json:"workspace_id"`
		EnvironmentName string                   `json:"environment_name"`
		Namespace       string                   `json:"namespace_prefix"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid compute connection payload", "")
		return
	}
	if s.compute == nil || !s.compute.SupportsDriver(body.Driver) {
		writeDomainError(w, "", domain.ErrUnsupportedAction, "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.fullStore.CreateComputeConnection(r.Context(), adminActor(r), domain.ComputeConnection{
		Name:            body.Name,
		Driver:          body.Driver,
		CredentialJSON:  body.CredentialJSON,
		EgressMode:      body.EgressMode,
		ProxyID:         body.ProxyID,
		MetadataJSON:    body.MetadataJSON,
		Enabled:         enabled,
		WorkspaceID:     body.WorkspaceID,
		EnvironmentName: body.EnvironmentName,
		NamespacePrefix: body.Namespace,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateComputeConnection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name            string                 `json:"name"`
		CredentialJSON  string                 `json:"credential_json"`
		EgressMode      domain.EgressMode      `json:"egress_mode"`
		ProxyID         optionalNullableString `json:"proxy_id"`
		MetadataJSON    string                 `json:"metadata_json"`
		Enabled         *bool                  `json:"enabled"`
		WorkspaceID     string                 `json:"workspace_id"`
		EnvironmentName string                 `json:"environment_name"`
		Namespace       string                 `json:"namespace_prefix"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid compute connection payload", "")
		return
	}
	prev, err := s.fullStore.GetComputeConnection(r.Context(), r.PathValue("id"), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	enabled := prev.Enabled
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	proxyID := prev.ProxyID
	if body.ProxyID.Set {
		proxyID = body.ProxyID.Value
	}
	updated, err := s.fullStore.UpdateComputeConnection(r.Context(), adminActor(r), domain.ComputeConnection{
		ID:              prev.ID,
		Name:            body.Name,
		Driver:          prev.Driver,
		CredentialJSON:  body.CredentialJSON,
		EgressMode:      body.EgressMode,
		ProxyID:         proxyID,
		MetadataJSON:    body.MetadataJSON,
		Enabled:         enabled,
		WorkspaceID:     body.WorkspaceID,
		EnvironmentName: body.EnvironmentName,
		NamespacePrefix: body.Namespace,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteComputeConnection(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteComputeConnection(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminVerifyComputeConnection(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeVerificationRequestError(w, domain.ErrComputeDisabled)
		return
	}
	var body struct {
		IdempotencyKey string `json:"idempotency_key"`
	}
	_ = decodeJSONBody(r, &body)
	idemKey := strings.TrimSpace(body.IdempotencyKey)
	if idemKey == "" {
		idemKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	job, err := s.compute.VerifyConnection(r.Context(), adminActor(r), r.PathValue("id"), idemKey)
	if err != nil {
		if job.ID != "" {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"job": job, "error": job.ErrorMessage,
				"error_category": verificationCategory(compute.ControlErrorCategory(err)),
			})
			return
		}
		writeVerificationRequestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleAdminListComputeArtifacts(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListComputeArtifacts(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminListComputeJobs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	depID := strings.TrimSpace(r.URL.Query().Get("deployment_id"))
	items, err := s.fullStore.ListComputeJobs(r.Context(), depID, limit)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}
