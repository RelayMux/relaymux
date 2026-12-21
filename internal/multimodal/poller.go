package multimodal

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

var webhookBackoff = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	45 * time.Second,
	2 * time.Minute,
	5 * time.Minute,
}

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
	defer func() { <-submissionsDone }()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	cleanupCounter := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stepCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			if err := s.processPolling(stepCtx); err != nil && ctx.Err() == nil {
				s.logger.Error("multimodal poller pass failed", "error", err)
			}
			if err := s.DeliverWebhooksOnce(stepCtx); err != nil && ctx.Err() == nil {
				s.logger.Error("task webhook delivery pass failed", "error", err)
			}
			cleanupCounter++
			if cleanupCounter%30 == 0 && s.media != nil {
				_, _ = s.media.CleanupExpired(stepCtx)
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
	err := s.processPolling(ctx)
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

func (s *Service) processPolling(ctx context.Context) error {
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
		s.drivePollingTask(ctx, task)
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
	slot := s.router.AcquireProviderSlot(prov.ID, prov.MaxConcurrency)
	if slot == nil {
		s.releaseQueuedLease(ctx, task)
		return
	}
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

func (s *Service) drivePollingTask(ctx context.Context, task domain.AsyncTask) {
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
		var waiting bool
		exec.HTTPExec, waiting, err = s.executionPoll(ctx, task, &exec)
		if err != nil || waiting {
			_ = s.store.UpdateTaskPollProgress(ctx, task.ID, s.nowFn().Add(2*time.Second), task.LeaseUntil)
			return
		}
	}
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
		result, stageErr := s.stagePendingMedia(ctx, task, prov, egressOpts, pollRes.Result, pollRes.PendingMedia)
		if stageErr != nil {
			_ = s.finalizeFailed(ctx, task, "media_stage_failed", "failed to custody media output", http.StatusBadGateway)
			return
		}
		_ = s.finalizeCompleted(ctx, task, bundle, route.UpstreamModel, parseJSONObject(task.RequestJSON), result, pollRes.Usage)
	default:
		code := pollRes.ErrorCode
		if code == "" {
			code = "upstream_failed"
		}
		msg := pollRes.ErrorMessage
		if msg == "" {
			msg = "multimodal task failed"
		}
		_ = s.finalizeFailed(ctx, task, code, msg, http.StatusBadGateway)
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

	var chargeMicro int64
	var lineItems json.RawMessage
	if snapRaw, snapErr := s.store.GetHoldRetailSnapshot(ctx, task.RequestID); snapErr == nil && strings.TrimSpace(snapRaw) != "" && snapRaw != "{}" {
		var book pricing.Book
		if json.Unmarshal([]byte(snapRaw), &book) == nil && len(book.Items) > 0 {
			if quote, qErr := book.RetailQuote(quantities); qErr == nil {
				chargeMicro = quote.Total
				lineItems, _ = json.Marshal(quote.Lines)
			}
		}
	}
	if chargeMicro == 0 && len(lineItems) == 0 {
		if m, mErr := s.store.GetModel(ctx, task.ModelID); mErr == nil {
			if book, bErr := pricing.Retail(m); bErr == nil {
				if quote, qErr := book.RetailQuoteWithOptions(quantities, reqOpts); qErr == nil {
					chargeMicro = quote.Total
					lineItems, _ = json.Marshal(quote.Lines)
				}
			}
		}
	}

	var supplierCost *domain.SupplierCost
	if att, aErr := s.store.GetPendingSupplierAttempt(ctx, task.RequestID); aErr == nil && strings.TrimSpace(att.Snapshot) != "" && att.Snapshot != "{}" {
		var p pricing.Purchase
		if json.Unmarshal([]byte(att.Snapshot), &p) == nil && p.Currency != "" {
			if conv, cErr := p.CostWithOptions(quantities, reqOpts, p.Base); cErr == nil {
				if orig, oErr := p.CostWithOptions(quantities, reqOpts, p.Currency); oErr == nil {
					supplierCost = &domain.SupplierCost{
						Attempt:       att.Attempt,
						OriginalMicro: orig.Total,
						CostMicro:     conv.Total,
					}
				}
			}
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
			ChargeMicro:   chargeMicro,
			LineItems:     lineItems,
			DurationMs:    int(now.Sub(task.CreatedAt).Milliseconds()),
			StatusCode:    http.StatusOK,
			CreatedAt:     now,
		},
	})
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
	return err
}

// DeliverWebhooksOnce dispatches due Outbox customer webhooks strictly via internal/egress (SSRF guarded).
func (s *Service) DeliverWebhooksOnce(ctx context.Context) error {
	now := s.nowFn()
	items, err := s.store.ListDueWebhookDeliveries(ctx, now, 25)
	if err != nil {
		return err
	}
	for _, item := range items {
		task, err := s.store.GetAsyncTask(ctx, item.TaskID, true)
		if err != nil {
			continue
		}
		ts := strconv.FormatInt(now.Unix(), 10)
		sig := SignWebhookPayload(task.WebhookSecret, ts, item.PayloadJSON)

		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		httpReq, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, item.URL, bytes.NewBufferString(item.PayloadJSON))
		if reqErr != nil {
			cancel()
			_ = s.store.MarkWebhookRetryOrFailed(ctx, item.EventID, 0, reqErr.Error(), nextRetryTime(now, item.Attempts), len(webhookBackoff))
			continue
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("X-RelayMux-Event-Id", item.EventID)
		httpReq.Header.Set("X-RelayMux-Timestamp", ts)
		if sig != "" {
			httpReq.Header.Set("X-RelayMux-Signature", sig)
		}

		resp, doErr := s.egress.Do(httpReq, egress.RequestOptions{
			Mode:         domain.EgressDirect,
			ExtraSecrets: []string{task.WebhookSecret},
		})
		cancel()
		if doErr != nil {
			// SSRF / egress blocks are terminal or retried safely without leaking secrets.
			maxAttempts := len(webhookBackoff)
			if egress.IsBlocked(doErr) {
				maxAttempts = 1
			}
			_ = s.store.MarkWebhookRetryOrFailed(ctx, item.EventID, 0, doErr.Error(), nextRetryTime(now, item.Attempts), maxAttempts)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			_ = s.store.MarkWebhookDelivered(ctx, item.EventID, resp.StatusCode)
		} else {
			_ = s.store.MarkWebhookRetryOrFailed(ctx, item.EventID, resp.StatusCode, fmt.Sprintf("http %d", resp.StatusCode), nextRetryTime(now, item.Attempts), len(webhookBackoff))
		}
	}
	return nil
}

// SignWebhookPayload formats `v1=<hex(HMAC-SHA256(secret, ts + "." + rawBody))>`.
func SignWebhookPayload(secret, timestamp, rawBody string) string {
	if strings.TrimSpace(secret) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write([]byte(rawBody))
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

func buildWebhookPayload(t domain.AsyncTask) string {
	if strings.TrimSpace(t.WebhookURL) == "" {
		return ""
	}
	b, err := json.Marshal(map[string]any{
		"event": "task." + string(t.Status),
		"task":  SanitizeTask(t),
	})
	if err != nil {
		return ""
	}
	return string(b)
}

func nextRetryTime(now time.Time, attempts int) time.Time {
	idx := attempts
	if idx < 0 {
		idx = 0
	}
	if idx >= len(webhookBackoff) {
		idx = len(webhookBackoff) - 1
	}
	return now.Add(webhookBackoff[idx])
}

func normalizedToQuantities(u pluginrt.NormalizedUsage, modality domain.Modality) pricing.Quantities {
	q := pricing.Quantities{pricing.Calls: 1}
	if v := u["calls"]; v > 0 {
		q[pricing.Calls] = v
	}
	if v := u["images"]; v > 0 {
		q[pricing.Images] = v
	}
	if v := u["characters"]; v > 0 {
		q[pricing.Characters] = v
	}
	input, hasInput := u["input_tokens"]
	output, hasOutput := u["output_tokens"]
	if hasInput || hasOutput {
		// Multimodal adapters report plain token counts. Per-token retail books
		// also require explicit quantities for the two cache meters.
		q[pricing.Input] = input
		q[pricing.Output] = output
		q[pricing.Cached] = 0
		q[pricing.Written] = 0
	}
	if modality == domain.ModalityAudio {
		for _, key := range []string{"audio_ms", "final_duration_ms", "duration_ms"} {
			if v, exists := u[key]; exists {
				q[pricing.AudioMS] = v
				break
			}
		}
	}
	if v := u["output_video_ms"]; v > 0 {
		q[pricing.OutputMS] = v
	}
	if v := u["input_video_ms"]; v > 0 {
		q[pricing.InputMS] = v
	}
	if secs := u["seconds"]; secs > 0 {
		ms := secs * 1000
		if modality == domain.ModalityAudio {
			if _, measured := q[pricing.AudioMS]; !measured {
				q[pricing.AudioMS] = ms
			}
		} else {
			if q[pricing.OutputMS] == 0 {
				q[pricing.OutputMS] = ms
			}
		}
	}
	return q
}
