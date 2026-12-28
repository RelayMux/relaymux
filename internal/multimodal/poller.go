package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

// Run executes the background Poller, customer webhook Outbox dispatcher, and expired media cleanup loop.
func (s *Service) Run(ctx context.Context) {
	submissionsDone := make(chan struct{})
	go func() {
		defer close(submissionsDone)
		ticker := time.NewTicker(s.pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				stepCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				if err := s.processQueued(stepCtx, ctx); err != nil && ctx.Err() == nil {
					s.logger.Error("multimodal submit pass failed", "error", err)
				}
				cancel()
			}
		}
	}()
	defer func() {
		<-submissionsDone
		s.mediaStageWG.Wait()
	}()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	cleanupCounter := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stepCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			if err := s.processPolling(stepCtx, ctx, true); err != nil && ctx.Err() == nil {
				s.logger.Error("multimodal poller pass failed", "error", err)
			}
			if err := s.DeliverWebhooksOnce(stepCtx); err != nil && ctx.Err() == nil {
				s.logger.Error("task webhook delivery pass failed", "error", err)
			}
			cleanupCounter++
			if cleanupCounter%30 == 0 && s.media != nil {
				if _, err := s.media.CleanupExpired(stepCtx); err != nil && ctx.Err() == nil {
					s.logger.Warn("media cleanup incomplete; will retry")
				}
				_ = s.SweepStaleTranscriptionInputs(stepCtx)
			}
			cancel()
		}
	}
}

// ProcessOnce runs a single deterministic pass of the leased Poller and timeout enforcer.
func (s *Service) ProcessOnce(ctx context.Context) error {
	pass, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return s.processOnce(pass, ctx)
}

func (s *Service) processOnce(ctx, workers context.Context) error {
	queuedDone := make(chan error, 1)
	go func() { queuedDone <- s.processQueued(ctx, workers) }()
	err := s.processPolling(ctx, workers, false)
	return errors.Join(err, <-queuedDone)
}

func (s *Service) processQueued(ctx, workers context.Context) error {
	s.queuedPass.Lock()
	defer s.queuedPass.Unlock()
	tasks, err := s.store.LeaseTaskLane(ctx, s.nowFn(), s.leaseDuration, max(20, s.pollConcurrency), true)
	if err != nil {
		return err
	}
	runTaskLane(ctx, tasks, s.pollConcurrency, func(task domain.AsyncTask) {
		if !s.nowFn().Before(task.TimeoutAt) {
			_ = s.finalizeFailed(ctx, task, "task_timeout", "async task exceeded execution timeout", http.StatusGatewayTimeout)
			return
		}
		if task.Status == domain.TaskQueued {
			s.driveQueuedTask(ctx, workers, task)
		}
	})
	return nil
}

func (s *Service) processPolling(ctx, workers context.Context, asyncStage bool) error {
	s.pollPass.Lock()
	defer s.pollPass.Unlock()
	now := s.nowFn()
	tasks, err := s.store.LeaseTaskLane(ctx, now, s.leaseDuration, max(20, s.pollConcurrency), false)
	if err != nil {
		return err
	}
	var polling []domain.AsyncTask
	var renewErr error
	for _, task := range tasks {
		if !now.Before(task.TimeoutAt) {
			_ = s.finalizeFailed(ctx, task, "task_timeout", "async task exceeded execution timeout", http.StatusGatewayTimeout)
			continue
		}
		switch task.Status {
		case domain.TaskSubmitting:
			if task.LeaseUntil != nil {
				err := s.store.RenewDispatch(ctx, store.Execution{Owner: task.ID}, *task.LeaseUntil, now, true)
				if err != nil && !errors.Is(err, domain.ErrConflict) {
					renewErr = errors.Join(renewErr, err)
				}
			}
		case domain.TaskInProgress:
			polling = append(polling, task)
		}
	}
	runTaskLane(ctx, polling, s.pollConcurrency, func(task domain.AsyncTask) {
		s.drivePollingTask(ctx, workers, asyncStage, task)
	})
	return errors.Join(renewErr, s.reconcileExecutions(ctx, now))
}

func (s *Service) driveQueuedTask(ctx, workers context.Context, task domain.AsyncTask) {
	bundle, err := s.store.RoutePlugin(ctx, task.RouteID, task.PluginID)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "plugin_missing", "bound plugin no longer available", http.StatusBadGateway)
		return
	}
	route, err := s.store.GetRoute(ctx, task.RouteID)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "route_missing", "bound route unavailable", http.StatusBadGateway)
		return
	}
	prov, err := s.store.GetProvider(ctx, task.ProviderID, true)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "provider_missing", "upstream service unavailable", http.StatusBadGateway)
		return
	}
	if prov.OutboundProfile.CloudProvider != "" &&
		(prov.OutboundProfile.CloudProvider != domain.CloudAzure || !azurePluginAllows(bundle.ID, task.Endpoint)) {
		_ = s.finalizeFailed(ctx, task, "unsupported_protocol", "cloud media operation unavailable", http.StatusBadGateway)
		return
	}
	manifest, err := s.plugins.Manifest(ctx, bundle.ID, bundle.SourceJS)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "plugin_error", err.Error(), http.StatusBadGateway)
		return
	}
	permit, status := s.router.AcquireProviderPermit(prov, 0)
	if status != router.PermitAcquired {
		s.releaseQueuedLease(ctx, task)
		return
	}
	slot := permit.Release
	cand := router.Candidate{Route: route, Provider: prov}
	if s.dispatchManaged(ctx, task, bundle, cand, slot) {
		return
	}
	// A queued adapter with a general submit timeout can outlive this poll pass.
	if manifest.LongSubmitFor(task.Endpoint) || (manifest.SubmitTimeoutSec > 0 && len(manifest.LongSubmitEndpoints) == 0) {
		s.startLongSubmit(ctx, workers, task, bundle, cand, manifest, slot)
		return
	}
	defer slot()
	if _, err := s.submitClaimedTask(ctx, task, bundle, cand, manifest, parseJSONObject(task.RequestJSON)); err != nil {
		s.logger.Error("task submission failed", "task", task.ID, "error", err)
	}
}

func (s *Service) drivePollingTask(ctx, workers context.Context, asyncStage bool, task domain.AsyncTask) {
	bundle, err := s.store.RoutePlugin(ctx, task.RouteID, task.PluginID)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "plugin_missing", "bound plugin no longer available", http.StatusBadGateway)
		return
	}
	route, err := s.store.GetRoute(ctx, task.RouteID)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "route_missing", "bound route unavailable", http.StatusBadGateway)
		return
	}
	prov, err := s.store.GetProvider(ctx, task.ProviderID, true)
	if err != nil {
		_ = s.finalizeFailed(ctx, task, "provider_missing", "upstream service unavailable", http.StatusBadGateway)
		return
	}
	if prov.OutboundProfile.CloudProvider != "" {
		_ = s.finalizeFailed(ctx, task, "unsupported_protocol", "cloud media polling is unavailable", http.StatusBadGateway)
		return
	}
	proxyRec, proxyErr := s.catalog.ResolveProxy(ctx, prov)
	if proxyErr != nil {
		_ = s.store.UpdateTaskPollProgress(ctx, task.ID, s.nowFn().Add(5*time.Second), task.LeaseUntil)
		return
	}
	egressOpts := egress.RequestOptions{
		Mode:         prov.EgressMode,
		ProxyRecord:  proxyRec,
		ExtraSecrets: []string{prov.APIKey},
	}

	exec := pluginrt.ExecutionContext{EgressOpts: egressOpts, MediaStager: pluginrt.DefaultMediaStager(s.media, task.ID, task.UserID)}
	if durableMediaPlugin(task.PluginID) {
		var waiting, detached bool
		exec.HTTPExec, waiting, detached, err = s.executionPoll(ctx, workers, asyncStage, task, &exec)
		if detached {
			return
		}
		if err != nil || waiting {
			_ = s.store.UpdateTaskPollProgress(ctx, task.ID, s.nowFn().Add(2*time.Second), task.LeaseUntil)
			return
		}
	}
	var upstream time.Duration
	exec.ObserveHTTP = func(elapsed time.Duration) { upstream += elapsed }
	pollRes, err := s.plugins.Poll(ctx, bundle.ID, bundle.SourceJS, pluginrt.PollInput{
		UpstreamTaskID: task.UpstreamTaskID,
		Model:          task.ModelID,
		UpstreamModel:  route.UpstreamModel,
		Endpoint:       task.Endpoint,
		Provider: pluginrt.ProviderConfig{
			BaseURL:      prov.BaseURL,
			APIKey:       prov.APIKey,
			ExtraHeaders: prov.ExtraHeaders,
		},
		RouteConfig: parseJSONObject(route.PluginConfigJSON),
		Attempts:    task.PollAttempts + 1,
	}, exec)
	if err != nil {
		s.logMediaStageFailure(ctx, task, upstream, err)
		// Transient poll errors reschedule with bounded backoff until timeout_at.
		backoffSec := min(30, 2*(task.PollAttempts+1))
		_ = s.store.UpdateTaskPollProgress(ctx, task.ID, s.nowFn().Add(time.Duration(backoffSec)*time.Second), task.LeaseUntil)
		return
	}

	if !s.nowFn().Before(task.TimeoutAt) {
		_ = s.finalizeFailed(ctx, task, "task_timeout", "execution deadline exceeded", 504)
		return
	}
	switch pollRes.Status {
	case "in_progress":
		delayMs := pollRes.PollAfterMs
		if delayMs <= 0 {
			delayMs = 3000
		}
		_ = s.store.UpdateTaskPollProgress(ctx, task.ID, s.nowFn().Add(time.Duration(delayMs)*time.Millisecond), task.LeaseUntil)
	case "completed":
		if len(pollRes.PendingMedia) == 0 {
			dbCtx, cancelDB := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
			defer cancelDB()
			_ = s.finalizeCompleted(dbCtx, task, bundle, route.UpstreamModel, parseJSONObject(task.RequestJSON), pollRes.Result, pollRes.Usage)
			return
		}
		stageAndFinalize := func(parent context.Context) {
			remaining := task.TimeoutAt.Sub(s.nowFn())
			if remaining <= 0 {
				dbCtx, cancelDB := context.WithTimeout(context.WithoutCancel(parent), 8*time.Second)
				defer cancelDB()
				_ = s.finalizeFailed(dbCtx, task, "task_timeout", "execution deadline exceeded", http.StatusGatewayTimeout)
				return
			}
			stageCtx, cancelStage := context.WithTimeout(parent, remaining)
			var finish func() time.Time
			if task.LeaseUntil != nil {
				stop := make(chan struct{})
				done := make(chan time.Time, 1)
				go s.renewTaskLease(stageCtx, cancelStage, task, stop, done)
				finish = func() time.Time {
					close(stop)
					return <-done
				}
			}
			result, stageErr := s.stagePendingMedia(stageCtx, task, prov, egressOpts, pollRes.Result, pollRes.PendingMedia)
			if finish != nil {
				lease := finish()
				task.LeaseUntil = &lease
			}
			stageErrCtx := stageCtx.Err()
			cancelStage()

			dbCtx, cancelDB := context.WithTimeout(context.WithoutCancel(parent), 8*time.Second)
			defer cancelDB()
			if stageErr != nil {
				s.logMediaStageFailure(dbCtx, task, upstream, stageErr)
				if parent.Err() != nil && s.nowFn().Before(task.TimeoutAt) {
					return
				}
				switch {
				case errors.Is(stageErr, context.DeadlineExceeded), errors.Is(stageErr, context.Canceled), stageErrCtx != nil:
					_ = s.finalizeFailed(dbCtx, task, "task_timeout", "execution deadline exceeded", http.StatusGatewayTimeout)
				case errors.Is(stageErr, domain.ErrEgressBlocked):
					_ = s.finalizeFailed(dbCtx, task, "egress_proxy_blocked", "isolated egress unavailable", http.StatusServiceUnavailable)
				default:
					_ = s.finalizeFailed(dbCtx, task, "media_stage_failed", "failed to custody media output", http.StatusBadGateway)
				}
				return
			}
			_ = s.finalizeCompleted(dbCtx, task, bundle, route.UpstreamModel, parseJSONObject(task.RequestJSON), result, pollRes.Usage)
		}
		if asyncStage {
			select {
			case s.mediaStage <- struct{}{}:
				s.mediaStageWG.Go(func() {
					defer func() { <-s.mediaStage }()
					stageAndFinalize(workers)
				})
			default:
				_ = s.store.UpdateTaskPollProgress(ctx, task.ID, s.nowFn().Add(2*time.Second), task.LeaseUntil)
			}
			return
		}
		stageAndFinalize(workers)
	default:
		code := pollRes.ErrorCode
		if code == "" {
			code = "upstream_failed"
		}
		msg := pollRes.ErrorMessage
		if msg == "" {
			msg = "multimodal task failed"
		}
		dbCtx, cancelDB := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancelDB()
		_ = s.finalizeFailed(dbCtx, task, code, msg, http.StatusBadGateway)
	}
}

func (s *Service) finalizeCompleted(
	ctx context.Context,
	task domain.AsyncTask,
	bundle domain.PluginBundle,
	upstreamModel string,
	reqPayload map[string]any,
	result map[string]any,
	rawUsage map[string]any,
) error {
	normUsage, err := s.plugins.NormalizeUsage(ctx, bundle.ID, bundle.SourceJS, pluginrt.UsageInput{
		RawUsage: rawUsage,
		Request:  reqPayload,
		Result:   result,
		Modality: task.Modality,
	})
	if err != nil {
		return s.finalizeFailed(ctx, task, "usage_invalid", "upstream usage could not be normalized", http.StatusBadGateway)
	}

	quantities := normalizedToQuantities(normUsage, task.Modality)
	reqOpts := pricing.ExtractRequestOptions(reqPayload)
	replay, err := pricing.EncodeReplayUsage(quantities, reqOpts)
	if err != nil {
		return err
	}

	quote, err := s.asyncRetailQuote(ctx, task, quantities, reqOpts)
	if err != nil {
		s.logger.Error("could not settle async retail snapshot", "task_id", task.ID, "error", err)
		return s.finalizeFailed(ctx, task, "billing_snapshot_invalid", "unable to settle pinned retail quote", http.StatusBadGateway)
	}
	lineItems, err := json.Marshal(quote.Lines)
	if err != nil {
		return err
	}

	var supplierCost *domain.SupplierCost
	if att, aErr := s.store.GetPendingSupplierAttempt(ctx, task.RequestID); aErr == nil && strings.TrimSpace(att.Snapshot) != "" && att.Snapshot != "{}" {
		if p, err := pricing.DecodePurchaseSnapshot(att.Snapshot); err == nil {
			if conv, cErr := p.CostWithOptions(quantities, reqOpts, p.Base); cErr == nil {
				if orig, oErr := p.CostWithOptions(quantities, reqOpts, p.Currency); oErr == nil {
					supplierCost = &domain.SupplierCost{
						Attempt:       att.Attempt,
						OriginalMicro: orig.Total,
						CostMicro:     conv.Total,
					}
				}
			}
		} else {
			s.logger.Error("could not settle async procurement snapshot", "task_id", task.ID, "error", err)
		}
	}

	resultBytes, _ := json.Marshal(result)
	if len(resultBytes) == 0 || string(resultBytes) == "null" {
		resultBytes = []byte("{}")
	}
	now := s.nowFn()
	completedTask := task
	completedTask.Status = domain.TaskCompleted
	completedTask.ResultJSON = string(resultBytes)
	completedTask.UpdatedAt = now
	completedTask.CompletedAt = &now

	webhookPayload := buildWebhookPayload(completedTask)
	_, err = s.store.FinalizeAsyncTask(ctx, store.FinalizeTaskRequest{
		ExpectedLease:  pollLease(task),
		TaskID:         task.ID,
		Status:         domain.TaskCompleted,
		ResultJSON:     string(resultBytes),
		WebhookPayload: webhookPayload,
		ReleaseHold:    false,
		SupplierCost:   supplierCost,
		Now:            now,
		Usage: domain.UsageRecord{
			RequestID:     task.RequestID,
			UserID:        task.UserID,
			APIKeyID:      task.APIKeyID,
			ModelID:       task.ModelID,
			ProviderID:    task.ProviderID,
			RouteID:       task.RouteID,
			UpstreamModel: upstreamModel,
			Protocol:      domain.ProtocolType("multimodal_" + string(task.Modality)),
			Endpoint:      task.Endpoint,
			InputTokens:   quantities[pricing.Input],
			OutputTokens:  quantities[pricing.Output],
			ChargeMicro:   quote.Total,
			LineItems:     lineItems,
			ReplayUsage:   replay,
			DurationMs:    int(now.Sub(task.CreatedAt).Milliseconds()),
			StatusCode:    http.StatusOK,
			CreatedAt:     now,
		},
	})
	s.cleanupTranscriptionInput(ctx, task)
	return err
}

func (s *Service) finalizeFailed(ctx context.Context, task domain.AsyncTask, errCode, errMsg string, statusCode int) error {
	now := s.nowFn()
	failedTask := task
	failedTask.Status = domain.TaskFailed
	failedTask.ErrorCode = errCode
	failedTask.ErrorMessage = errMsg
	failedTask.UpdatedAt = now
	failedTask.CompletedAt = &now

	_, err := s.store.FinalizeAsyncTask(ctx, store.FinalizeTaskRequest{
		ExpectedLease:  pollLease(task),
		TaskID:         task.ID,
		Status:         domain.TaskFailed,
		ResultJSON:     "{}",
		ErrorCode:      errCode,
		ErrorMessage:   errMsg,
		WebhookPayload: buildWebhookPayload(failedTask),
		ReleaseHold:    true,
		Now:            now,
		Usage: domain.UsageRecord{
			RequestID:  task.RequestID,
			UserID:     task.UserID,
			APIKeyID:   task.APIKeyID,
			ModelID:    task.ModelID,
			ProviderID: task.ProviderID,
			RouteID:    task.RouteID,
			Protocol:   domain.ProtocolType("multimodal_" + string(task.Modality)),
			Endpoint:   task.Endpoint,
			DurationMs: int(now.Sub(task.CreatedAt).Milliseconds()),
			StatusCode: statusCode,
			ErrorCode:  errCode,
			CreatedAt:  now,
		},
	})
	s.cleanupTranscriptionInput(ctx, task)
	return err
}

func (s *Service) finalizeCancelled(ctx context.Context, task domain.AsyncTask) error {
	now := s.nowFn()
	cancelledTask := task
	cancelledTask.Status = domain.TaskCancelled
	cancelledTask.ErrorCode = "task_cancelled"
	cancelledTask.ErrorMessage = "task cancelled"
	cancelledTask.UpdatedAt = now
	cancelledTask.CompletedAt = &now

	_, err := s.store.FinalizeAsyncTask(ctx, store.FinalizeTaskRequest{
		TaskID:         task.ID,
		Status:         domain.TaskCancelled,
		ResultJSON:     "{}",
		ErrorCode:      "task_cancelled",
		ErrorMessage:   "task cancelled",
		WebhookPayload: buildWebhookPayload(cancelledTask),
		ReleaseHold:    true,
		Now:            now,
		Usage: domain.UsageRecord{
			RequestID:  task.RequestID,
			UserID:     task.UserID,
			APIKeyID:   task.APIKeyID,
			ModelID:    task.ModelID,
			ProviderID: task.ProviderID,
			RouteID:    task.RouteID,
			Protocol:   domain.ProtocolType("multimodal_" + string(task.Modality)),
			Endpoint:   task.Endpoint,
			DurationMs: int(now.Sub(task.CreatedAt).Milliseconds()),
			StatusCode: 499,
			ErrorCode:  "task_cancelled",
			CreatedAt:  now,
		},
	})
	s.cleanupTranscriptionInput(ctx, task)
	return err
}
