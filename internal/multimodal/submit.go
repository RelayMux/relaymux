package multimodal

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
)

func (s *Service) submitClaimedTask(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, payload map[string]any) (domain.AsyncTask, error) {
	claimed, err := s.claimSubmit(ctx, &task)
	if err != nil {
		return domain.AsyncTask{}, err
	}
	if claimed {
		if manifest.SubmitTimeoutSec > 0 {
			err = s.runLeasedSubmit(ctx, task, bundle, cand, manifest, payload)
		} else {
			err = s.runSubmit(ctx, task, bundle, cand, manifest, payload, nil)
		}
		if err != nil {
			return domain.AsyncTask{}, err
		}
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.store.GetAsyncTask(readCtx, task.ID, false)
}

func (s *Service) claimSubmit(ctx context.Context, task *domain.AsyncTask) (bool, error) {
	lease := s.nowFn().Add(s.leaseDuration)
	claimed, err := s.store.TransitionTaskSubmitting(ctx, task.ID, lease, task.LeaseUntil)
	if claimed {
		task.Status, task.LeaseUntil = domain.TaskSubmitting, &lease
	}
	return claimed, err
}

func (s *Service) startLongSubmit(tick, workers context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, slot func()) {
	started := false
	defer func() {
		if !started {
			slot()
		}
	}()
	select {
	case s.longSubmit <- struct{}{}:
	default:
		s.releaseQueuedLease(tick, task)
		return
	}
	claimed, err := s.claimSubmit(tick, &task)
	if err != nil || !claimed {
		<-s.longSubmit
		if err != nil {
			s.logger.Error("claim long submission failed", "task", task.ID, "error", err)
		}
		return
	}
	started = true
	go func() {
		defer func() { <-s.longSubmit }()
		defer slot()
		if err := s.runLeasedSubmit(workers, task, bundle, cand, manifest, parseJSONObject(task.RequestJSON)); err != nil {
			s.logger.Error("long submission failed", "task", task.ID, "error", err)
		}
	}()
}

func (s *Service) runLeasedSubmit(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, payload map[string]any) error {
	ctx, cancel := context.WithDeadline(ctx, task.TimeoutAt)
	defer cancel()
	stop := make(chan struct{})
	done := make(chan time.Time, 1)
	go s.renewSubmitLease(ctx, cancel, task, stop, done)
	return s.runSubmit(ctx, task, bundle, cand, manifest, payload, func() time.Time {
		close(stop)
		return <-done
	})
}

func (s *Service) renewSubmitLease(ctx context.Context, cancel context.CancelFunc, task domain.AsyncTask, stop <-chan struct{}, done chan<- time.Time) {
	lease := *task.LeaseUntil
	ticker := time.NewTicker(s.leaseDuration / 3)
	defer ticker.Stop()
	defer func() { done <- lease }()
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := s.nowFn()
			next := now.Add(s.leaseDuration)
			renewCtx, closeRenew := context.WithTimeout(ctx, s.leaseDuration/3)
			ok, err := s.store.RenewTaskLease(renewCtx, task.ID, lease, next, now)
			closeRenew()
			if err != nil || !ok {
				if err != nil && ctx.Err() == nil {
					s.logger.Error("renew submit lease failed", "task", task.ID, "error", err)
				}
				cancel()
				return
			}
			lease = next
		}
	}
}

func (s *Service) runSubmit(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, payload map[string]any, finish func() time.Time) error {
	result, err := s.invokeSubmit(ctx, task, bundle, cand, manifest, payload)
	if finish != nil {
		lease := finish()
		task.LeaseUntil = &lease
	}

	// Persist the outcome with a short independent budget after host I/O finishes.
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrEgressBlocked):
			return s.finalizeFailed(dbCtx, task, "egress_proxy_blocked", "isolated egress unavailable", http.StatusServiceUnavailable)
		case errors.Is(err, domain.ErrMediaUnavailable):
			return s.finalizeFailed(dbCtx, task, "media_stage_failed", "failed to custody media output", http.StatusBadGateway)
		case ctx.Err() != nil:
			return s.finalizeFailed(dbCtx, task, "task_timeout", "submission timed out", http.StatusGatewayTimeout)
		default:
			return s.finalizeFailed(dbCtx, task, "plugin_submit_error", "upstream submission failed", http.StatusBadGateway)
		}
	}
	switch result.Status {
	case "in_progress":
		if result.UpstreamTaskID == "" {
			return s.finalizeFailed(dbCtx, task, "upstream_failed", "upstream task identifier missing", http.StatusBadGateway)
		}
		delayMs := result.PollAfterMs
		if delayMs <= 0 {
			delayMs = manifest.PollIntervalMs
		}
		moved, err := s.store.TransitionTaskInProgress(dbCtx, task.ID, result.UpstreamTaskID, s.nowFn().Add(time.Duration(delayMs)*time.Millisecond), task.LeaseUntil)
		if err == nil && !moved {
			got, getErr := s.store.GetAsyncTask(dbCtx, task.ID, false)
			if getErr == nil && got.Status == domain.TaskCancelled {
				task.UpstreamTaskID = result.UpstreamTaskID
				_ = s.tryUpstreamCancel(dbCtx, task)
			}
		}
		return err
	case "completed":
		if task.Endpoint == "/v1/audio/speech" && ResultAssetID(result.Result, "audio") == "" {
			return s.finalizeFailed(dbCtx, task, "media_stage_failed", "speech result missing a hosted audio asset", http.StatusBadGateway)
		}
		return s.finalizeCompleted(dbCtx, task, bundle, cand.Route.UpstreamModel, payload, result.Result, result.Usage)
	default:
		code := result.ErrorCode
		if code == "" {
			code = "upstream_failed"
		}
		msg := result.ErrorMessage
		if msg == "" {
			msg = "multimodal task submission failed"
		}
		return s.finalizeFailed(dbCtx, task, code, msg, http.StatusBadGateway)
	}
}

func (s *Service) invokeSubmit(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, payload map[string]any) (pluginrt.SubmitResult, error) {
	proxy, err := s.catalog.ResolveProxy(ctx, cand.Provider)
	if err != nil {
		return pluginrt.SubmitResult{}, err
	}
	opts := egress.RequestOptions{Mode: cand.Provider.EgressMode, ProxyRecord: proxy, ExtraSecrets: []string{cand.Provider.APIKey}}
	view := pluginrt.ProviderConfig{BaseURL: cand.Provider.BaseURL, APIKey: cand.Provider.APIKey, ExtraHeaders: cand.Provider.ExtraHeaders}
	exec := pluginrt.ExecutionContext{
		EgressOpts: opts, MediaStager: pluginrt.DefaultMediaStager(s.media, task.ID, task.UserID),
		IOTimeout: time.Duration(manifest.SubmitTimeoutSec) * time.Second,
	}
	if cand.Provider.OutboundProfile.CloudProvider != "" {
		if cand.Provider.OutboundProfile.CloudProvider != domain.CloudAzure || !azurePluginAllows(bundle.ID, task.Endpoint) {
			return pluginrt.SubmitResult{}, domain.ErrUnsupportedProtocol
		}
		if task.Endpoint == "/v1/images/edits" {
			return s.submitAzureImageEdit(ctx, task, cand, payload, opts)
		}
		exec, err = s.azurePluginContext(task, cand.Provider, cand.Route.UpstreamModel, opts)
		if err != nil {
			return pluginrt.SubmitResult{}, err
		}
		view = pluginrt.ProviderConfig{BaseURL: azurePluginBase}
	}
	pluginPayload := payload
	if task.Endpoint == MusicTranscriptionEndpoint {
		pluginPayload = sanitizeTranscriptionPluginPayload(payload)
		exec.HTTPExec = s.transcriptionSubmitHTTPExec(task, cand, payload, opts)
	}
	result, err := s.plugins.Submit(ctx, bundle.ID, bundle.SourceJS, pluginrt.SubmitInput{
		RequestID: task.RequestID, Request: pluginPayload, Model: task.ModelID, UpstreamModel: cand.Route.UpstreamModel, Endpoint: task.Endpoint,
		Provider:    view,
		RouteConfig: parseJSONObject(cand.Route.PluginConfigJSON),
	}, exec)
	if err == nil && cand.Provider.OutboundProfile.CloudProvider != "" && result.Status == "in_progress" {
		return pluginrt.SubmitResult{}, domain.ErrUnsupportedProtocol
	}
	if err == nil && result.Status == "completed" {
		result.Result, err = s.stagePendingMedia(ctx, task, cand.Provider, opts, result.Result, result.PendingMedia)
		if err != nil {
			err = domain.ErrMediaUnavailable
		}
	}
	return result, err
}
