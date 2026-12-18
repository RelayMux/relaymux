package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

func (s *Service) dispatchWorkflow(ctx context.Context, t domain.AsyncTask, b domain.PluginBundle, c router.Candidate, e store.Execution, target domain.DeploymentTarget) {
	select {
	case s.dispatch <- struct{}{}:
	default:
		return
	}
	started := false
	defer func() {
		if !started {
			<-s.dispatch
		}
	}()
	a, err := s.store.GetPendingSupplierAttempt(ctx, t.RequestID)
	if err != nil || a.RouteID != t.RouteID || a.ProviderID != t.ProviderID || a.Snapshot == "" || a.Snapshot == "{}" {
		if s.nowFn().Sub(t.CreatedAt) > s.leaseDuration {
			_ = s.finalizeFailed(ctx, t, "purchase_unavailable", "procurement snapshot unavailable", 503)
		}
		return
	}
	proxy, err := s.catalog.ResolveProxy(ctx, c.Provider)
	if err != nil {
		_ = s.finalizeFailed(ctx, t, "egress_proxy_blocked", "isolated egress proxy unavailable", 503)
		return
	}
	storage, err := ops.ExecutionStorage(ctx, s.store, s.egress, target.DeliveryRoot)
	if err != nil {
		s.logger.Error("execution storage unavailable", "task", t.ID)
		return
	}
	e.Owner, e.Request, e.Deadline = t.ID, t.RequestID, t.TimeoutAt.Unix()
	d := ops.Dispatch{Execution: e, Storage: storage, URL: strings.TrimRight(c.Provider.BaseURL, "/") + t.Endpoint, Token: c.Provider.APIKey,
		Options: egress.RequestOptions{Mode: c.Provider.EgressMode, ProxyRecord: proxy, ExtraSecrets: []string{c.Provider.APIKey}}}
	// This HTTP boundary accepts one local dispatch intent, never an arbitrary
	// plugin-controlled URL. No signed storage capability enters the JS runtime.
	var payload map[string]any
	capture := func(_ context.Context, r pluginrt.HTTPRequestInput, _ egress.RequestOptions) (pluginrt.HTTPResponseOutput, error) {
		if payload != nil || r.Method != "POST" || r.URL != d.URL || json.Unmarshal([]byte(r.Body), &payload) != nil || payload["request_id"] != e.Request {
			return pluginrt.HTTPResponseOutput{}, domain.ErrInvalidConfig
		}
		body, _ := json.Marshal(map[string]string{"id": e.Request})
		return pluginrt.HTTPResponseOutput{Status: 202, Body: string(body)}, nil
	}
	sub, err := s.plugins.Submit(ctx, b.ID, b.SourceJS, pluginrt.SubmitInput{RequestID: e.Request, Request: parseJSONObject(t.RequestJSON), Model: t.ModelID,
		UpstreamModel: c.Route.UpstreamModel, Endpoint: t.Endpoint, Provider: pluginrt.ProviderConfig{BaseURL: c.Provider.BaseURL}, RouteConfig: parseJSONObject(c.Route.PluginConfigJSON)}, pluginrt.ExecutionContext{HTTPExec: capture})
	if err != nil || sub.Status != "in_progress" || sub.UpstreamTaskID != e.Request || payload == nil {
		_ = s.finalizeFailed(ctx, t, "plugin_submit_error", "invalid workflow dispatch", 400)
		return
	}
	if err = d.Prepare(payload); err != nil {
		_ = s.finalizeFailed(ctx, t, "dispatch_unavailable", "unable to prepare dispatch", 503)
		return
	}
	if err = s.store.ReserveExecution(ctx, d.Execution, t); err != nil {
		if !errors.Is(err, domain.ErrConflict) {
			s.logger.Error("reserve workflow dispatch failed", "task", t.ID)
		}
		return
	}
	started = true
	go s.sendWorkflow(context.WithoutCancel(ctx), d, *t.LeaseUntil)
}

func (s *Service) sendWorkflow(parent context.Context, d ops.Dispatch, lease time.Time) {
	defer func() { <-s.dispatch }()
	e := d.Execution
	ctx, cancel := context.WithDeadline(parent, time.Unix(e.Deadline-30, 0))
	defer cancel()
	tick := time.NewTicker(s.leaseDuration / 3)
	defer tick.Stop()
	type outcome struct{ phase, handle string }
	done := make(chan outcome, 1)
	go func() { p, h := d.Send(ctx); done <- outcome{p, h} }()
	for {
		select {
		case <-tick.C:
			next := s.nowFn().Add(s.leaseDuration)
			if err := s.store.RenewDispatch(ctx, e, lease, next, false); err != nil {
				return
			}
			lease = next
		case out := <-done:
			if err := s.store.RecordExecution(ctx, e, out.phase, out.handle, s.nowFn().Unix()); err != nil {
				s.logger.Error("workflow response pending reconciliation", "task", e.Owner)
				return
			}
			if err := s.store.RenewDispatch(ctx, e, lease, s.nowFn(), true); err != nil && !errors.Is(err, domain.ErrConflict) {
				s.logger.Error("workflow lease expired", "task", e.Owner)
			}
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) executionPoll(ctx context.Context, t domain.AsyncTask, exec *pluginrt.ExecutionContext) (pluginrt.HTTPExecutor, bool, error) {
	_, target, err := s.store.ManagedTarget(ctx, t.RouteID, "")
	if err != nil || !target.Durable() {
		return nil, false, err
	}
	e, err := s.store.Execution(ctx, t.RequestID)
	if err != nil {
		return nil, true, err
	}
	c, err := ops.ExecutionStorage(ctx, s.store, s.egress, target.DeliveryRoot)
	if err != nil {
		return nil, true, err
	}
	raw, err := c.ObserveExecution(ctx, s.store, e)
	if err != nil || raw == nil {
		return nil, true, err
	}
	var out struct {
		Status string
		Result struct {
			Image struct {
				Data string `json:"b64_json"`
				Mime string `json:"mime_type"`
			}
		}
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, true, domain.ErrConflict
	}
	if out.Status == "completed" {
		image := out.Result.Image
		if image.Data == "" || image.Mime != "image/png" {
			return nil, true, domain.ErrConflict
		}
		stored, err := exec.MediaStager(ctx, pluginrt.StageMediaInput{DataBase64: image.Data, ContentType: image.Mime}, exec.EgressOpts)
		if err != nil {
			return nil, true, err
		}
		exec.MediaStager = func(_ context.Context, in pluginrt.StageMediaInput, _ egress.RequestOptions) (pluginrt.StageMediaOutput, error) {
			if in.DataBase64 != image.Data || in.ContentType != image.Mime {
				return pluginrt.StageMediaOutput{}, domain.ErrConflict
			}
			return stored, nil
		}
	}
	return func(_ context.Context, r pluginrt.HTTPRequestInput, _ egress.RequestOptions) (pluginrt.HTTPResponseOutput, error) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL, "/v1/image-jobs/"+e.Request) {
			return pluginrt.HTTPResponseOutput{}, domain.ErrInvalidConfig
		}
		return pluginrt.HTTPResponseOutput{Status: 200, Body: string(raw)}, nil
	}, false, nil
}

func (s *Service) reconcileExecutions(ctx context.Context, now time.Time) error {
	list, err := s.store.DueExecutions(ctx, now)
	if err != nil {
		return err
	}
	for _, e := range list {
		a, err := s.store.GetComputeArtifact(ctx, e.Artifact)
		if err != nil {
			return err
		}
		b, err := s.store.WorkloadBuild(ctx, a)
		if err != nil {
			return err
		}
		c, err := ops.ExecutionStorage(ctx, s.store, s.egress, b.Target.DeliveryRoot)
		if err != nil {
			return err
		}
		if e.Terminal() {
			if err = c.DeleteExecution(ctx, e.Key()); err == nil {
				err = s.store.CleanExecution(ctx, e.Request)
			}
		} else {
			_, err = c.ObserveExecution(ctx, s.store, e)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func pollLease(t domain.AsyncTask) *time.Time {
	if t.PluginID == "workflow-image" && t.Status == domain.TaskInProgress {
		return t.LeaseUntil
	}
	return nil
}

func (s *Service) dispatchManaged(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, c router.Candidate) bool {
	if task.PluginID != "workflow-image" {
		return false
	}
	e, target, err := s.store.ManagedTarget(ctx, task.RouteID, "")
	if err != nil {
		s.logger.Error("managed target lookup failed", "task", task.ID)
		return true
	}
	if !target.Durable() {
		return false
	}
	s.dispatchWorkflow(ctx, task, bundle, c, e, target)
	return true
}
