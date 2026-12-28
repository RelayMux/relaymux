package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) handleAdminGetComputeDeployment(w http.ResponseWriter, r *http.Request) {
	dep, err := s.fullStore.GetComputeDeployment(r.Context(), r.PathValue("id"), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	revs, err := s.fullStore.ListComputeRevisions(r.Context(), dep.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	jobs, err := s.fullStore.ListComputeJobs(r.Context(), dep.ID, 30)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	pending, err := s.fullStore.PendingExecutions(r.Context(), dep.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pending_executions": pending,
		"deployment":         s.scaledownDeployment(r, dep),
		"revisions":          revs,
		"jobs":               jobs,
	})
}

func (s *Server) handleAdminDeleteComputeDeployment(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteComputeDeployment(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminCreateComputeDeployment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slug         string `json:"slug"`
		PreviousID   string `json:"previous_deployment_id"`
		LeaseID      string `json:"lease_id"`
		ConnectionID string `json:"connection_id"`
		ArtifactID   string `json:"artifact_id"`
		AppName      string `json:"app_name"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid deployment payload", "")
		return
	}
	conn, err := s.fullStore.GetComputeConnection(r.Context(), body.ConnectionID, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	art, err := s.fullStore.GetComputeArtifact(r.Context(), body.ArtifactID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if art.Driver != conn.Driver {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "artifact driver does not match connection driver", "")
		return
	}
	appName, ok := defaultModalAppName(conn, body.Slug, body.AppName)
	if !ok {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "Modal app_name must start with the connection namespace prefix", "")
		return
	}
	created, err := s.fullStore.CreateComputeDeployment(r.Context(), adminActor(r), domain.ComputeDeployment{
		PreviousDeploymentID: body.PreviousID,
		LeaseID:              body.LeaseID,
		Slug:                 body.Slug,
		ConnectionID:         conn.ID,
		ArtifactID:           art.ID,
		Driver:               conn.Driver,
		AppName:              appName,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, s.scaledownDeployment(r, created))
}

func (s *Server) handleAdminDeployCompute(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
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
	job, dep, err := s.compute.StartDeploy(r.Context(), adminActor(r), r.PathValue("id"), idemKey)
	if err != nil {
		if errors.Is(err, domain.ErrReconcileRequired) || (job.ID != "" && errors.Is(err, domain.ErrConflict)) {
			writeJSON(w, http.StatusConflict, map[string]any{"job": job, "deployment": s.scaledownDeployment(r, dep), "error": err.Error()})
			return
		}
		if errors.Is(err, compute.ErrUncertainOutcome) {
			writeJSON(w, http.StatusAccepted, map[string]any{"job": job, "deployment": s.scaledownDeployment(r, dep), "error": err.Error()})
			return
		}
		if job.ID != "" {
			msg := job.ErrorMessage
			if msg == "" {
				msg = err.Error()
			}
			writeJSON(w, http.StatusBadGateway, map[string]any{"job": job, "deployment": s.scaledownDeployment(r, dep), "error": msg})
			return
		}
		writeDomainError(w, "", err, "")
		return
	}
	status := http.StatusAccepted
	if job.Status == domain.ComputeJobSucceeded {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"job": job, "deployment": s.scaledownDeployment(r, dep)})
}

func (s *Server) handleAdminReconcileCompute(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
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
	job, dep, err := s.compute.Reconcile(r.Context(), adminActor(r), r.PathValue("id"), idemKey)
	if err != nil {
		if job.ID != "" {
			writeJSON(w, http.StatusBadGateway, map[string]any{"job": job, "deployment": dep, "error": job.ErrorMessage})
			return
		}
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job, "deployment": dep})
}

func (s *Server) handleAdminHealthCompute(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
		return
	}
	dep, err := s.compute.HealthCheck(r.Context(), adminActor(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployment": dep})
}

func (s *Server) handleAdminComputePublishPreview(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
		return
	}
	preview, err := s.compute.PublishPreview(r.Context(), r.PathValue("id"), r.URL.Query().Get("model_id"))
	if err != nil {
		priceError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleAdminPublishCompute(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
		return
	}
	var req compute.PublishRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid publish payload", "")
		return
	}
	res, err := s.compute.Publish(r.Context(), adminActor(r), r.PathValue("id"), req)
	if errors.Is(err, compute.ErrModelChangedSincePreview) {
		writeProtocolError(w, "", http.StatusConflict, "model_changed_since_preview", err.Error(), "")
		return
	}
	if err != nil {
		priceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminWithdrawCompute(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
		return
	}
	dep, err := s.compute.Withdraw(r.Context(), adminActor(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployment": dep})
}

func (s *Server) handleAdminDrainStopCompute(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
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
	job, dep, err := s.compute.StartDrainAndStop(r.Context(), adminActor(r), r.PathValue("id"), idemKey)
	if err != nil {
		if job.ID != "" {
			status := http.StatusBadGateway
			if errors.Is(err, compute.ErrUncertainOutcome) {
				status = http.StatusAccepted
			}
			if errors.Is(err, domain.ErrReconcileRequired) || errors.Is(err, domain.ErrRouteDraining) || errors.Is(err, domain.ErrConflict) {
				status = http.StatusConflict
			}
			msg := job.ErrorMessage
			if msg == "" {
				msg = err.Error()
			}
			writeJSON(w, status, map[string]any{"job": job, "deployment": s.scaledownDeployment(r, dep), "error": msg})
			return
		}
		writeDomainError(w, "", err, "")
		return
	}
	status := http.StatusAccepted
	if job.Status == domain.ComputeJobSucceeded {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"job": job, "deployment": s.scaledownDeployment(r, dep)})
}

func (s *Server) scaledownDeployment(r *http.Request, d domain.ComputeDeployment) any {
	return struct {
		domain.ComputeDeployment
		compute.ScaledownView
	}{d, s.compute.DeploymentScaledownView(r.Context(), d)}
}

func (s *Server) handleAdminSetScaledown(w http.ResponseWriter, r *http.Request) {
	if s.compute == nil || !s.compute.Enabled() {
		writeDomainError(w, "", domain.ErrComputeDisabled, "")
		return
	}
	var body struct {
		Override json.RawMessage `json:"scaledown_window_override"`
	}
	var desired *int
	if decodeJSONBody(r, &body) != nil || json.Unmarshal(body.Override, &desired) != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "provide an integer scaledown_window_override or null", "")
		return
	}
	d, err := s.compute.UpdateScaledownWindow(r.Context(), adminActor(r), r.PathValue("id"), desired)
	s.writeScaledownResult(w, r, d, err)
}

func (s *Server) handleAdminScaledownOperation(readOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.compute == nil || !s.compute.Enabled() {
			writeDomainError(w, "", domain.ErrComputeDisabled, "")
			return
		}
		action := s.compute.SyncScaledownWindow
		if readOnly {
			action = s.compute.ReadScaledownWindow
		}
		d, err := action(r.Context(), adminActor(r), r.PathValue("id"))
		s.writeScaledownResult(w, r, d, err)
	}
}

func (s *Server) writeScaledownResult(w http.ResponseWriter, r *http.Request, d domain.ComputeDeployment, err error) {
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployment": s.scaledownDeployment(r, d)})
}
