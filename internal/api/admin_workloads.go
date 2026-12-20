package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) registerWorkloads() {
	const base = "/api/v1/admin/compute/"
	s.mux.HandleFunc("GET "+base+"workloads", s.requireAdmin(s.listWorkloads))
	s.mux.HandleFunc("POST "+base+"workloads/preflight", s.requireAdmin(s.planWorkload))
	s.mux.HandleFunc("POST "+base+"workloads/register", s.requireAdmin(s.planWorkload))
	s.mux.HandleFunc("POST "+base+"leases", s.requireAdmin(s.leaseAction))
	s.mux.HandleFunc("POST "+base+"leases/{id}/{action}", s.requireAdmin(s.leaseAction))
	s.mux.HandleFunc("POST "+base+"deployments/{id}/trial", s.requireAdmin(s.trial))
}

func (s *Server) listWorkloads(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	leases, err := s.fullStore.ResourceLeases(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	builds := map[string]domain.WorkloadBuild{}
	digests := map[string]map[string]string{}
	arts, err := s.fullStore.ListComputeArtifacts(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	for _, a := range arts {
		if !strings.HasPrefix(a.ID, "build-") {
			continue
		}
		b, e := s.fullStore.WorkloadBuild(ctx, a)
		if errors.Is(e, domain.ErrNotFound) {
			continue
		}
		if e != nil {
			writeDomainError(w, "", e, "")
			return
		}
		bp, rt, build, e := b.Digests()
		if e != nil {
			writeDomainError(w, "", e, "")
			return
		}
		digests[a.ID] = map[string]string{"blueprint": bp, "runtime": rt, "build": build}
		builds[a.ID] = b
	}
	resp := s.compute.Profiles()
	resp["builds"] = builds
	resp["digests"] = digests
	resp["leases"] = leases
	writeJSON(w, 200, resp)
}

func strictBody(r *http.Request, out any) error {
	return strictBodyLimit(r, out, 64<<10)
}

func strictBodyLimit(r *http.Request, out any, limit int64) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, limit))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return domain.ErrInvalidConfig
	}
	return nil
}

func (s *Server) planWorkload(w http.ResponseWriter, r *http.Request) {
	var req compute.PlanRequest
	if err := strictBody(r, &req); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	save := r.URL.Path == "/api/v1/admin/compute/workloads/register"
	b, err := s.compute.Plan(r.Context(), adminActor(r), req, save)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	bp, rt, art, err := b.Digests()
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, 200, map[string]any{"blueprint": bp, "runtime": rt, "build": art, "artifact": b.Artifact, "target": b.Target, "registered": save})
}

func (s *Server) leaseAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ArtifactID string `json:"artifact_id"`
		Key        string `json:"idempotency_key"`
		Confirm    string `json:"confirm"`
	}
	if err := strictBody(r, &req); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	id, action := r.PathValue("id"), r.PathValue("action")
	var l domain.ResourceLease
	var err error
	if action == "" && req.Confirm == "acquire" {
		l, err = s.compute.AcquireLease(r.Context(), adminActor(r), req.ArtifactID, req.Key)
	} else if id != "" && req.Confirm == action {
		l, err = s.compute.OperateLease(r.Context(), adminActor(r), id, action)
	} else {
		err = domain.ErrInvalidConfig
	}
	if errors.Is(err, compute.ErrUncertainOutcome) || errors.Is(err, domain.ErrReconcileRequired) {
		writeJSON(w, 409, map[string]any{"error": "observe resource before retry", "lease": l})
		return
	}
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, 200, l)
}

func (s *Server) trial(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JobID  string         `json:"job_id"`
		Lookup bool           `json:"lookup"`
		Key    string         `json:"idempotency_key"`
		Inputs map[string]any `json:"inputs"`
	}
	// A 2 MiB portable input image becomes up to 2.67 MiB of base64.
	if err := strictBodyLimit(r, &req, 3<<20); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	var result compute.TrialResult
	var err error
	if req.Lookup {
		result, err = s.compute.LookupTrial(r.Context(), adminActor(r), r.PathValue("id"), req.Key, req.JobID)
	} else {
		result, err = s.compute.Trial(r.Context(), adminActor(r), r.PathValue("id"), req.Key, req.Inputs)
	}
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if result.Pending {
		writeJSON(w, 202, result)
		return
	}
	writeJSON(w, 200, result)
}
