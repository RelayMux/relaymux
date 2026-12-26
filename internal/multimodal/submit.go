package multimodal

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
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
		err = s.runLeasedSubmit(ctx, task, bundle, cand, manifest, payload)
		if err != nil {
			return domain.AsyncTask{}, err
		}
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.store.GetAsyncTask(readCtx, task.ID, false)
}

func (s *Service) claimSubmit(ctx context.Context, task *domain.AsyncTask) (bool, error) {
	if task.Status != domain.TaskQueued {
		return false, nil
	}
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
	ctx, cancel := context.WithTimeout(ctx, max(0, task.TimeoutAt.Sub(s.nowFn())))
	defer cancel()
	var finish func() time.Time
	if task.LeaseUntil != nil {
		stop := make(chan struct{})
		done := make(chan time.Time, 1)
		go s.renewTaskLease(ctx, cancel, task, stop, done)
		finish = func() time.Time {
			close(stop)
			return <-done
		}
	}
	return s.runSubmit(ctx, task, bundle, cand, manifest, payload, finish)
}

func (s *Service) renewTaskLease(ctx context.Context, cancel context.CancelFunc, task domain.AsyncTask, stop <-chan struct{}, done chan<- time.Time) {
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
					s.logger.Error("renew task lease failed", "task", task.ID, "error", err)
				}
				cancel()
				return
			}
			lease = next
		}
	}
}

func (s *Service) runSubmit(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, payload map[string]any, finish func() time.Time) error {
	remaining := task.TimeoutAt.Sub(s.nowFn())
	if remaining <= 0 {
		if finish != nil {
			lease := finish()
			task.LeaseUntil = &lease
		}
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		return s.finalizeFailed(dbCtx, task, "task_timeout", "submission timed out", http.StatusGatewayTimeout)
	}
	taskCtx, stopTask := context.WithTimeout(ctx, remaining)
	defer stopTask()

	submitBudget := remaining
	if manifest.SubmitTimeoutSec > 0 {
		submitBudget = min(submitBudget, time.Duration(manifest.SubmitTimeoutSec)*time.Second)
	}
	submitCtx, stopSubmit := context.WithTimeout(taskCtx, submitBudget)
	result, opts, upstream, err := s.invokeSubmit(submitCtx, task, bundle, cand, manifest, payload)
	if err == nil && submitCtx.Err() != nil {
		err = submitCtx.Err()
	}
	stopSubmit()

	// Decouple pending_media staging and hosted image dimension verification from
	// submit_timeout_sec so large outputs can finish within the remaining task.TimeoutAt.
	if err == nil && result.Status == "completed" && len(result.PendingMedia) > 0 {
		result.Result, err = s.stagePendingMedia(taskCtx, task, cand.Provider, opts, result.Result, result.PendingMedia)
		if err != nil {
			err = errors.Join(domain.ErrMediaUnavailable, err)
		}
	}
	if err != nil {
		s.logMediaStageFailure(context.WithoutCancel(ctx), task, upstream, err)
	}

	var imageFailure string
	if err == nil && result.Status == "completed" && bundle.ID == "gemini-image" {
		imageFailure = s.checkHostedImageDimensions(taskCtx, task, payload, result.Result)
	}
	if err == nil && taskCtx.Err() != nil {
		err = taskCtx.Err()
	}
	if finish != nil {
		lease := finish()
		task.LeaseUntil = &lease
	}

	// Persist the outcome with a short independent budget after host I/O finishes.
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	if imageFailure != "" {
		s.expireRejectedImages(dbCtx, task)
	}
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			return s.finalizeFailed(dbCtx, task, "task_timeout", "submission timed out", http.StatusGatewayTimeout)
		case errors.Is(err, domain.ErrEgressBlocked):
			return s.finalizeFailed(dbCtx, task, "egress_proxy_blocked", "isolated egress unavailable", http.StatusServiceUnavailable)
		case errors.Is(err, domain.ErrMediaUnavailable):
			return s.finalizeFailed(dbCtx, task, "media_stage_failed", "failed to custody media output", http.StatusBadGateway)
		default:
			return s.finalizeFailed(dbCtx, task, "plugin_submit_error", "upstream submission failed", http.StatusBadGateway)
		}
	}
	if imageFailure == "image_dimensions_mismatch" {
		return s.finalizeFailed(dbCtx, task, imageFailure, "Generated image dimensions do not match the request", http.StatusBadGateway)
	}
	if imageFailure != "" {
		return s.finalizeFailed(dbCtx, task, imageFailure, "Could not verify the generated image dimensions", http.StatusBadGateway)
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
		status := http.StatusBadGateway
		if isInvalidRequestErrorCode(code) {
			status = http.StatusBadRequest
		}
		return s.finalizeFailed(dbCtx, task, code, msg, status)
	}
}

func isInvalidRequestErrorCode(code string) bool {
	switch code {
	case "invalid_image_request", "invalid_video_request", "invalid_audio_request", "invalid_speech_request", "invalid_sound_request":
		return true
	default:
		return false
	}
}

func (s *Service) invokeSubmit(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, cand router.Candidate, manifest pluginrt.Manifest, payload map[string]any) (pluginrt.SubmitResult, egress.RequestOptions, time.Duration, error) {
	proxy, err := s.catalog.ResolveProxy(ctx, cand.Provider)
	if err != nil {
		return pluginrt.SubmitResult{}, egress.RequestOptions{}, 0, err
	}
	opts := egress.RequestOptions{Mode: cand.Provider.EgressMode, ProxyRecord: proxy, ExtraSecrets: []string{cand.Provider.APIKey}}
	view := pluginrt.ProviderConfig{BaseURL: cand.Provider.BaseURL, APIKey: cand.Provider.APIKey, ExtraHeaders: cand.Provider.ExtraHeaders}
	exec := pluginrt.ExecutionContext{EgressOpts: opts, MediaStager: pluginrt.DefaultMediaStager(s.media, task.ID, task.UserID)}
	if cand.Provider.OutboundProfile.CloudProvider != "" {
		if cand.Provider.OutboundProfile.CloudProvider != domain.CloudAzure || !azurePluginAllows(bundle.ID, task.Endpoint) {
			return pluginrt.SubmitResult{}, opts, 0, domain.ErrUnsupportedProtocol
		}
		if task.Endpoint == "/v1/images/edits" {
			res, err := s.submitAzureImageEdit(ctx, task, cand, payload, opts)
			return res, opts, 0, err
		}
		exec, err = s.azurePluginContext(task, cand.Provider, cand.Route.UpstreamModel, opts)
		if err != nil {
			return pluginrt.SubmitResult{}, opts, 0, err
		}
		view = pluginrt.ProviderConfig{BaseURL: azurePluginBase}
	}
	pluginPayload := payload
	if task.Endpoint == MusicTranscriptionEndpoint {
		pluginPayload = sanitizeTranscriptionPluginPayload(payload)
		exec.HTTPExec = s.transcriptionSubmitHTTPExec(task, cand, payload, opts)
	}
	var upstream time.Duration
	exec.IOTimeout = time.Duration(manifest.SubmitTimeoutSec) * time.Second
	exec.ObserveHTTP = func(elapsed time.Duration) { upstream += elapsed }
	result, err := s.plugins.Submit(ctx, bundle.ID, bundle.SourceJS, pluginrt.SubmitInput{
		RequestID: task.RequestID, Request: pluginPayload, Model: task.ModelID, UpstreamModel: cand.Route.UpstreamModel, Endpoint: task.Endpoint,
		Provider:    view,
		RouteConfig: parseJSONObject(cand.Route.PluginConfigJSON),
	}, exec)
	if err == nil && cand.Provider.OutboundProfile.CloudProvider != "" && result.Status == "in_progress" {
		return pluginrt.SubmitResult{}, opts, upstream, domain.ErrUnsupportedProtocol
	}
	return result, opts, upstream, err
}

const (
	maxImageHeaderBytes = 1 << 20
	maxImageEdge        = 32768
)

func (s *Service) checkHostedImageDimensions(ctx context.Context, task domain.AsyncTask, request, result map[string]any) string {
	dimensions, _ := result["image_dimensions"].(map[string]any)
	if dimensions == nil {
		// Old stored adapters do not attest to a dimensioned request.
		if (request["size"] != nil && request["size"] != "auto") || request["aspect_ratio"] != nil || request["image_size"] != nil {
			return "invalid_image_output"
		}
		dimensions = map[string]any{"guarantee": "observed"}
		if result != nil {
			result["image_dimensions"] = dimensions
		}
	}
	images, _ := result["data"].([]any)
	if len(images) == 0 {
		return "invalid_image_output"
	}
	for _, raw := range images {
		item, _ := raw.(map[string]any)
		id, _ := item["asset_id"].(string)
		w, h, err := s.hostedImageSize(ctx, task, id)
		if err != nil {
			return "invalid_image_output"
		}
		if !matchesImageDimensions(dimensions, w, h) {
			return "image_dimensions_mismatch"
		}
		item["width"], item["height"] = w, h
	}
	return ""
}

func (s *Service) hostedImageSize(ctx context.Context, task domain.AsyncTask, id string) (int, int, error) {
	if s.media == nil || id == "" {
		return 0, 0, domain.ErrMediaUnavailable
	}
	opened, err := s.media.OpenAssetForUser(ctx, id, task.UserID)
	if err != nil {
		return 0, 0, err
	}
	defer opened.Stream.Body.Close()
	if opened.Asset.TaskID == nil || *opened.Asset.TaskID != task.ID {
		return 0, 0, domain.ErrNotFound
	}
	return decodeImageDimensions(opened.Stream.Body, opened.Asset.SizeBytes)
}

func (s *Service) expireRejectedImages(ctx context.Context, task domain.AsyncTask) {
	// Keep time in the detached DB budget for finalization and releasing the hold.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	assets, err := s.store.ListMediaAssetsByTask(ctx, task.UserID, task.ID, s.nowFn())
	for _, asset := range assets {
		_, transitionErr := s.store.TransitionMediaAssetStatus(ctx, asset.ID, domain.MediaReady, domain.MediaExpired, s.nowFn())
		err = errors.Join(err, transitionErr)
	}
	if err != nil {
		s.logger.Warn("could not expire rejected images", "request_id", task.RequestID, "task_id", task.ID)
	}
}

func matchesImageDimensions(spec map[string]any, width, height int) bool {
	switch spec["guarantee"] {
	case "observed":
		return true
	case "exact_pixels":
		return spec["width"] == float64(width) && spec["height"] == float64(height)
	case "aspect_ratio":
		return matchesImageRatio(spec["aspect_ratio"], width, height) || matchesImageRatio(spec["rounded_aspect_ratio"], width, height)
	default:
		return false
	}
}

func matchesImageRatio(value any, width, height int) bool {
	ratio, _ := value.(string)
	left, right, ok := strings.Cut(ratio, ":")
	x, xErr := strconv.Atoi(left)
	y, yErr := strconv.Atoi(right)
	if !ok || xErr != nil || yErr != nil || x < 1 || y < 1 || x > 32 || y > 32 {
		return false
	}
	if x == y {
		return width == height
	}
	actual, expected := int64(width)*int64(y), int64(height)*int64(x)
	// The non-square tiers round to the model's pixel grid.
	return 100*(max(actual, expected)-min(actual, expected)) <= 2*expected
}

func decodeImageDimensions(body io.Reader, size int64) (int, int, error) {
	r := bufio.NewReader(io.LimitReader(body, maxImageHeaderBytes))
	header, err := r.Peek(12)
	if err != nil {
		return 0, 0, err
	}
	var w, h int
	if string(header[:4]) == "RIFF" && string(header[8:]) == "WEBP" {
		w, h, err = decodeWebPDimensions(r, size)
	} else {
		var config image.Config
		var format string
		config, format, err = image.DecodeConfig(r)
		if format != "png" && format != "jpeg" {
			return 0, 0, domain.ErrInvalidConfig
		}
		w, h = config.Width, config.Height
	}
	if err != nil {
		return 0, 0, err
	}
	if w < 1 || h < 1 || w > maxImageEdge || h > maxImageEdge {
		return 0, 0, domain.ErrInvalidConfig
	}
	return w, h, nil
}

// Decode the static WebP frame header. An extended canvas must match its actual frame.
func decodeWebPDimensions(r *bufio.Reader, size int64) (int, int, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, 0, err
	}
	remaining := int64(binary.LittleEndian.Uint32(header[4:8])) - 4
	if remaining < 8 || remaining+12 != size {
		return 0, 0, domain.ErrInvalidConfig
	}
	var canvasW, canvasH int
	for remaining >= 8 {
		if _, err := io.ReadFull(r, header[:8]); err != nil {
			return 0, 0, err
		}
		kind := string(header[:4])
		n := int64(binary.LittleEndian.Uint32(header[4:8]))
		padded := n + n%2
		remaining -= 8 + padded
		if remaining < 0 {
			return 0, 0, domain.ErrInvalidConfig
		}
		switch kind {
		case "VP8X":
			if canvasW != 0 || n != 10 {
				return 0, 0, domain.ErrInvalidConfig
			}
			if _, err := io.ReadFull(r, header[:10]); err != nil {
				return 0, 0, err
			}
			if header[0]&0xc3 != 0 || header[1] != 0 || header[2] != 0 || header[3] != 0 {
				return 0, 0, domain.ErrInvalidConfig
			}
			canvasW = 1 + (int(header[4]) | int(header[5])<<8 | int(header[6])<<16)
			canvasH = 1 + (int(header[7]) | int(header[8])<<8 | int(header[9])<<16)
		case "VP8 ", "VP8L":
			w, h, err := decodeWebPFrame(r, kind, n)
			if err == nil && canvasW != 0 && (w != canvasW || h != canvasH) {
				err = domain.ErrInvalidConfig
			}
			return w, h, err
		case "ANIM", "ANMF":
			return 0, 0, domain.ErrInvalidConfig
		default:
			if _, err := io.CopyN(io.Discard, r, padded); err != nil {
				return 0, 0, err
			}
		}
	}
	return 0, 0, domain.ErrInvalidConfig
}

func decodeWebPFrame(r io.Reader, kind string, size int64) (int, int, error) {
	var frame [10]byte
	if kind == "VP8L" {
		if size < 5 {
			return 0, 0, domain.ErrInvalidConfig
		}
		if _, err := io.ReadFull(r, frame[:5]); err != nil {
			return 0, 0, err
		}
		bits := binary.LittleEndian.Uint32(frame[1:5])
		if frame[0] != 0x2f || bits>>29 != 0 {
			return 0, 0, domain.ErrInvalidConfig
		}
		return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, nil
	}
	if size < 10 {
		return 0, 0, domain.ErrInvalidConfig
	}
	if _, err := io.ReadFull(r, frame[:]); err != nil {
		return 0, 0, err
	}
	if frame[0]&1 != 0 || frame[3] != 0x9d || frame[4] != 0x01 || frame[5] != 0x2a {
		return 0, 0, domain.ErrInvalidConfig
	}
	return int(binary.LittleEndian.Uint16(frame[6:8]) & 0x3fff), int(binary.LittleEndian.Uint16(frame[8:10]) & 0x3fff), nil
}
