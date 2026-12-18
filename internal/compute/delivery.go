package compute

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/store"
)

func (s *Service) observeControl(ctx context.Context, d domain.ComputeDeployment, dc DriverContext, drv Driver) error {
	if d.LeaseID != "" {
		l, err := s.store.GetResourceLease(ctx, d.LeaseID)
		if err != nil {
			return err
		}
		dc.Lease = &l
	}
	ctx, cancel := context.WithTimeout(ctx, defaultHealthTimeout)
	defer cancel()
	b, err := s.buildFor(ctx, d)
	if err != nil {
		return err
	}
	dc.Build = &b
	o, err := drv.Observe(ctx, dc, d)
	if err != nil {
		return err
	}
	if o.State != RemoteStateRunning || o.BaseURL != d.BaseURL || o.RemoteAppID != d.RemoteAppID {
		return domain.ErrDeploymentNotHealthy
	}
	return nil
}

func (s *Service) durableTrial(ctx context.Context, a domain.Actor, d domain.ComputeDeployment, b domain.WorkloadBuild, dc DriverContext, job domain.ComputeJob, created bool, id string, inputs map[string]any) (TrialResult, error) {
	out := TrialResult{JobID: job.ID}
	storage, err := ops.ExecutionStorage(ctx, s.store, s.egress, b.Target.DeliveryRoot)
	if err != nil {
		return out, err
	}
	e := store.Execution{Request: id, Owner: job.ID, Deployment: d.ID, Revision: d.Revision, Artifact: d.ArtifactID, Deadline: job.CreatedAt.Unix() + domain.ExecutionSeconds}
	if created || job.Status == domain.ComputeJobQueued {
		call := ops.Dispatch{Execution: e, Storage: storage, URL: d.BaseURL + b.Blueprint.Policy.Endpoint, Token: d.InferenceSecret,
			Options: egress.RequestOptions{Mode: dc.Connection.EgressMode, ProxyRecord: dc.ProxyRecord, ExtraSecrets: []string{d.InferenceSecret}}}
		if err = call.Prepare(inputs); err != nil {
			return out, err
		}
		select {
		case s.trials <- struct{}{}:
		default:
			return out, domain.ErrConflict
		}
		if err = s.store.ClaimTrial(ctx, a, job, d, call.Execution); err != nil {
			<-s.trials
			return out, err
		}
		go s.sendTrial(context.WithoutCancel(ctx), call)
		out.Pending = true
		return out, nil
	}
	saved, err := s.store.Execution(ctx, id)
	if err != nil {
		return out, err
	}
	digest, err := domain.ContentDigest(inputs)
	if err != nil || saved.Digest != digest || saved.Artifact != e.Artifact || saved.Owner != job.ID {
		return out, domain.ErrConflict
	}
	return s.observeTrial(ctx, a, d, job, saved, storage)
}

func (s *Service) sendTrial(parent context.Context, call ops.Dispatch) {
	defer func() { <-s.trials }()
	e := call.Execution
	ctx, cancel := context.WithDeadline(parent, time.Unix(e.Deadline-30, 0))
	defer cancel()
	phase, handle := call.Send(ctx)
	save, done := context.WithTimeout(parent, 5*time.Second)
	defer done()
	if err := s.store.RecordExecution(save, e, phase, handle, s.nowFn().Unix()); err != nil || phase == "unknown" {
		if err = s.store.MarkComputeJobNeedsReconcile(save, e.Owner, "", "", "observe original trial"); err != nil {
			s.logger.Error("trial reconciliation required", "job", e.Owner)
		}
	}
}

func (s *Service) observeTrial(ctx context.Context, a domain.Actor, d domain.ComputeDeployment, j domain.ComputeJob, e store.Execution, c *ops.S3Client) (TrialResult, error) {
	out := TrialResult{JobID: j.ID}
	if j.Status == domain.ComputeJobFailed {
		return out, domain.ErrUpstreamUnavailable
	}
	raw, err := c.ObserveExecution(ctx, s.store, e)
	if err != nil {
		return out, err
	}
	if raw == nil {
		out.Pending = true
		if s.nowFn().Unix() >= e.Deadline {
			return out, errors.Join(domain.ErrReconcileRequired, s.store.MarkComputeJobNeedsReconcile(ctx, j.ID, d.RemoteAppID, "", "trial deadline exceeded"))
		}
		return out, nil
	}
	var r struct {
		Status string
		Result struct {
			Text  string
			Image struct {
				Data string `json:"b64_json"`
			}
		}
	}
	ok := json.Unmarshal(raw, &r) == nil && r.Status == "completed"
	b, err := s.buildFor(ctx, d)
	if err != nil {
		return out, err
	}
	if ok && b.Blueprint.Modality == domain.ModalityImage && r.Result.Image.Data != "" {
		data, err := base64.StdEncoding.DecodeString(r.Result.Image.Data)
		cfg, ce := png.DecodeConfig(bytes.NewReader(data))
		ok = err == nil && ce == nil && cfg.Width <= 1024 && cfg.Height <= 1024
		if ok {
			_, err = png.Decode(bytes.NewReader(data))
			ok = err == nil
		}
		out.PNG, out.Width, out.Height = r.Result.Image.Data, cfg.Width, cfg.Height
	} else {
		out.Text = r.Result.Text
		ok = ok && b.Blueprint.Modality == domain.ModalityLLM && len(out.Text) > 0
	}
	if !ok && j.Status == domain.ComputeJobSucceeded {
		return TrialResult{}, domain.ErrMediaUnavailable
	}
	if !ok || s.nowFn().Unix() >= e.Deadline && j.Status != domain.ComputeJobSucceeded {
		return TrialResult{}, errors.Join(domain.ErrUpstreamUnavailable, s.store.FinishComputeJob(ctx, j.ID, domain.ComputeJobFailed, d.RemoteAppID, "", "{}", "invalid or late trial result"))
	}
	if j.Status != domain.ComputeJobSucceeded {
		if err = s.store.FinishComputeJob(ctx, j.ID, domain.ComputeJobSucceeded, d.RemoteAppID, "", `{"trial":true}`, ""); err != nil {
			return out, err
		}
	}
	if d.LifecycleState == domain.ComputeStateDeployed && d.HealthStatus == "control_ready" {
		d.HealthStatus = "healthy"
		d.LifecycleState = domain.ComputeStateHealthy
		now := s.nowFn()
		d.LastHealthAt = &now
		_, err = s.store.UpdateComputeDeployment(ctx, a, "compute.trial.verified", d)
	}
	return out, err
}

// LookupTrial never allocates or dispatches. The operator can recover without
// retaining prompts, media or credentials in the browser.
func (s *Service) LookupTrial(ctx context.Context, a domain.Actor, id, key, jobID string) (TrialResult, error) {
	var out TrialResult
	if !s.enabled {
		return out, domain.ErrComputeDisabled
	}
	d, err := s.store.GetComputeDeployment(ctx, id, true)
	if err != nil {
		return out, err
	}
	req, _ := domain.ContentDigest([]string{id, key})
	var job domain.ComputeJob
	if jobID != "" {
		job, err = s.store.GetComputeJob(ctx, jobID)
		if err == nil && !strings.HasPrefix(job.IdempotencyKey, "trial-") {
			return out, domain.ErrInvalidConfig
		}
		req = strings.TrimPrefix(job.IdempotencyKey, "trial-")
	} else {
		job, err = s.store.GetComputeJobByIdempotencyKey(ctx, "trial-"+req)
	}
	if err != nil {
		return out, err
	}
	if job.DeploymentID == nil || *job.DeploymentID != id || job.Revision != d.Revision {
		return out, domain.ErrConflict
	}
	saved, err := s.store.Execution(ctx, req)
	if err != nil {
		return out, err
	}
	if saved.Artifact != d.ArtifactID || saved.Owner != job.ID {
		return out, domain.ErrConflict
	}
	b, err := s.buildFor(ctx, d)
	if err != nil {
		return out, err
	}
	storage, err := ops.ExecutionStorage(ctx, s.store, s.egress, b.Target.DeliveryRoot)
	if err != nil {
		return out, err
	}
	return s.observeTrial(ctx, a, d, job, saved, storage)
}
