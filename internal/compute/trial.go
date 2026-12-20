package compute

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func (s *Service) buildFor(ctx context.Context, d domain.ComputeDeployment) (domain.WorkloadBuild, error) {
	a, err := s.store.GetComputeArtifact(ctx, d.ArtifactID)
	if err != nil {
		return domain.WorkloadBuild{}, err
	}
	return s.store.WorkloadBuild(ctx, a)
}

func (s *Service) verifyRuntime(ctx context.Context, d domain.ComputeDeployment, body io.Reader) error {
	b, err := s.buildFor(ctx, d)
	if err != nil {
		return err
	}
	bp, rt, _, err := b.Digests()
	var h struct{ Blueprint, Runtime string }
	if err != nil || json.NewDecoder(io.LimitReader(body, 4096)).Decode(&h) != nil || h.Blueprint != bp || h.Runtime != rt {
		return domain.ErrDeploymentNotHealthy
	}
	return nil
}

type TrialResult struct {
	Pending bool        `json:"pending,omitempty"`
	JobID   string      `json:"job_id,omitempty"`
	Text    string      `json:"text,omitempty"`
	PNG     string      `json:"png,omitempty"`
	Width   int         `json:"width,omitempty"`
	Height  int         `json:"height,omitempty"`
	Media   *trialMedia `json:"media,omitempty"`
}

type trialMedia struct {
	domain.PortableMedia
	MIME string `json:"mime_type"`
}

// Trial is operator-only inference against a verified, unpublished revision.
// Use the same mutation lock as stop. Never store prompts or media in control-plane logs.
func (s *Service) Trial(ctx context.Context, a domain.Actor, id, key string, inputs map[string]any) (TrialResult, error) {
	var result TrialResult
	if !s.enabled {
		return result, domain.ErrComputeDisabled
	}
	if key == "" || len(key) > 128 || inputs == nil {
		return result, domain.ErrInvalidConfig
	}
	d, err := s.store.GetComputeDeployment(ctx, id, true)
	if err != nil {
		return result, err
	}
	if d.InferenceSecret == "" || d.PublishedRouteID != nil {
		return result, domain.ErrDeploymentNotHealthy
	}
	b, err := s.buildFor(ctx, d)
	if err != nil {
		return result, err
	}
	ready := d.LifecycleState == domain.ComputeStateHealthy && d.HealthStatus == "healthy"
	if !ready && !(b.Target.Durable() && d.LifecycleState == domain.ComputeStateDeployed && d.HealthStatus == "control_ready") {
		return result, domain.ErrDeploymentNotHealthy
	}
	_, dc, drv, err := s.resolveDriverContext(ctx, d.ConnectionID)
	if err != nil {
		return result, err
	}
	if b.Target.Durable() {
		if err = s.observeControl(ctx, d, dc, drv); err != nil {
			return result, err
		}
	}
	w := b.Blueprint
	reqID, _ := domain.ContentDigest([]string{id, key})
	if _, portable := portableCatalog.Models[b.Runtime.Engine]; portable {
		if !b.Target.Durable() || !validPortableTrial(w, inputs) {
			return result, domain.ErrInvalidConfig
		}
	} else if w.Modality == domain.ModalityImage {
		raw, err := json.Marshal(w.Workflow)
		if err != nil {
			return result, err
		}
		var g domain.Workflow
		if json.Unmarshal(raw, &g) != nil || g.Validate() != nil || g.CheckInputs(inputs) != nil {
			return result, domain.ErrInvalidConfig
		}
		inputs["request_id"] = reqID
	} else {
		text, ok := inputs["prompt"].(string)
		if !ok || len(inputs) != 1 || len(text) == 0 || len(text) > 2048 {
			return result, domain.ErrInvalidConfig
		}
		inputs = map[string]any{"messages": []map[string]string{{"role": "user", "content": text}}, "max_tokens": 128}
	}
	inputs["model"] = w.Policy.ModelID
	job, created, err := s.store.CreateOrGetComputeJob(ctx, domain.ComputeJob{DeploymentID: &id, ConnectionID: d.ConnectionID, Revision: d.Revision, IdempotencyKey: "trial-" + reqID, Action: domain.ComputeActionHealthCheck})
	if err == nil && b.Target.Durable() {
		return s.durableTrial(ctx, a, d, b, dc, job, created, reqID, inputs)
	}
	if err != nil || !created {
		return result, errors.Join(domain.ErrConflict, err)
	}
	if err = s.store.ClaimMutation(ctx, job, d, s.nowFn().Add(defaultJobLease)); err == nil {
		err = s.store.AuditTrial(ctx, a, id)
		if err == nil {
			callCtx, cancel := context.WithTimeout(ctx, 9*time.Minute)
			defer cancel()
			err = s.infer(callCtx, dc, d, w, inputs, &result)
		}
	}
	status, msg := domain.ComputeJobSucceeded, ""
	if err != nil {
		status, msg = domain.ComputeJobFailed, "trial failed"
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	finish := s.store.FinishComputeJob(save, job.ID, status, d.RemoteAppID, "", "{}", msg)
	return result, errors.Join(err, finish)
}

func validPortableTrial(w domain.WorkloadBlueprint, inputs map[string]any) bool {
	for key := range inputs {
		if _, ok := w.Inputs[key]; !ok {
			return false
		}
	}
	switch w.Modality {
	case domain.ModalityImage:
		value, ok := inputs["image_base64"].(string)
		return ok && len(value) > 0 && len(value) <= base64.StdEncoding.EncodedLen(2<<20) && inputs["output_format"] != "webp"
	case domain.ModalityAudio:
		return hasTrialInput(inputs, "prompt", "lyrics", "caption", "instructions", "input", "reference_audio", "reference_audio_url")
	case domain.ModalityVideo:
		return hasTrialInput(inputs, "video_url", "source_video") || inputs["reference_video_urls"] != nil || inputs["reference_videos"] != nil
	default:
		return false
	}
}

func hasTrialInput(inputs map[string]any, fields ...string) bool {
	for _, field := range fields {
		if value, ok := inputs[field].(string); ok && value != "" {
			return true
		}
	}
	return false
}

func (s *Service) infer(ctx context.Context, dc DriverContext, d domain.ComputeDeployment, w domain.WorkloadBlueprint, inputs map[string]any, out *TrialResult) error {
	var reply struct {
		ID, Status string
		Choices    []struct{ Message struct{ Content string } }
		Result     struct {
			Image struct {
				B64 string `json:"b64_json"`
			}
		}
	}
	request := func(method, path string, data io.Reader) error {
		r, err := http.NewRequestWithContext(ctx, method, d.BaseURL+path, data)
		if err != nil {
			return domain.ErrInvalidConfig
		}
		r.Header.Set("Authorization", "Bearer "+d.InferenceSecret)
		r.Header.Set("Content-Type", "application/json")
		resp, err := s.egress.Do(r, egress.RequestOptions{Mode: dc.Connection.EgressMode, ProxyRecord: dc.ProxyRecord, ExtraSecrets: []string{d.InferenceSecret}})
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("%w: worker HTTP %d", domain.ErrUpstreamUnavailable, resp.StatusCode)
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&reply) != nil {
			return domain.ErrUpstreamUnavailable
		}
		return nil
	}
	data, err := json.Marshal(inputs)
	if err != nil {
		return err
	}
	if err = request("POST", w.Policy.Endpoint, bytes.NewReader(data)); err != nil {
		return err
	}
	if w.Modality == domain.ModalityLLM {
		if len(reply.Choices) != 1 || reply.Choices[0].Message.Content == "" {
			return domain.ErrUpstreamUnavailable
		}
		out.Text = reply.Choices[0].Message.Content
		return nil
	}
	if reply.ID != inputs["request_id"] {
		return domain.ErrUpstreamUnavailable
	}
	path := "/v1/image-jobs/" + reply.ID
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
		reply.Status = ""
		if err = request("GET", path, nil); err != nil {
			return err
		}
		switch reply.Status {
		case "in_progress":
			continue
		case "completed":
			raw, err := base64.StdEncoding.DecodeString(reply.Result.Image.B64)
			if err != nil {
				return domain.ErrUpstreamUnavailable
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width > 1024 || cfg.Height > 1024 {
				return domain.ErrUpstreamUnavailable
			}
			out.Width, out.Height, out.PNG = cfg.Width, cfg.Height, reply.Result.Image.B64
			return nil
		default:
			return domain.ErrUpstreamUnavailable
		}
	}
}
