package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

func durableMediaPlugin(id string) bool {
	return id == "workflow-image" || id == "managed-image" || binaryMediaPlugin(id)
}

func binaryMediaPlugin(id string) bool {
	return id == "ace-step-music" || id == "managed-music" || id == "managed-video"
}

func (s *Service) dispatchWorkflow(ctx context.Context, t domain.AsyncTask, b domain.PluginBundle, c router.Candidate, e store.Execution, target domain.DeploymentTarget, slot func()) {
	select {
	case s.dispatch <- struct{}{}:
	default:
		defer slot()
		s.releaseQueuedLease(ctx, t)
		return
	}
	started := false
	defer func() {
		if !started {
			<-s.dispatch
			slot()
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
	d := ops.Dispatch{Execution: e, Storage: storage, Media: binaryMediaPlugin(t.PluginID), URL: strings.TrimRight(c.Provider.BaseURL, "/") + t.Endpoint, Token: c.Provider.APIKey,
		Options: egress.RequestOptions{Mode: c.Provider.EgressMode, ProxyRecord: proxy, ExtraSecrets: []string{c.Provider.APIKey}}}
	// This HTTP boundary accepts one local dispatch intent, never an arbitrary
	// plugin-controlled URL. No signed storage capability enters the JS runtime.
	var payload map[string]any
	request := parseJSONObject(t.RequestJSON)
	capture := func(_ context.Context, r pluginrt.HTTPRequestInput, _ egress.RequestOptions) (pluginrt.HTTPResponseOutput, error) {
		if payload != nil || r.Method != "POST" || r.URL != d.URL || json.Unmarshal([]byte(r.Body), &payload) != nil || payload == nil ||
			(b.ID == "workflow-image" && payload["request_id"] != e.Request) || (b.ID != "ace-step-music" && payload["model"] != c.Route.UpstreamModel) {
			return pluginrt.HTTPResponseOutput{}, domain.ErrInvalidConfig
		}
		if b.ID == "ace-step-music" {
			aceStepDispatch(payload, request, c.Route.UpstreamModel)
		}
		body, _ := json.Marshal(map[string]string{"id": e.Request})
		return pluginrt.HTTPResponseOutput{Status: 202, Body: string(body)}, nil
	}
	sub, err := s.plugins.Submit(ctx, b.ID, b.SourceJS, pluginrt.SubmitInput{RequestID: e.Request, Request: request, Model: t.ModelID,
		UpstreamModel: c.Route.UpstreamModel, Endpoint: t.Endpoint, Provider: pluginrt.ProviderConfig{BaseURL: c.Provider.BaseURL}, RouteConfig: parseJSONObject(c.Route.PluginConfigJSON)}, pluginrt.ExecutionContext{HTTPExec: capture})
	if err != nil || sub.Status != "in_progress" || sub.UpstreamTaskID != e.Request || payload == nil {
		_ = s.finalizeFailed(ctx, t, "plugin_submit_error", "invalid workflow dispatch", 400)
		return
	}
	if target.PipelineURL != "" {
		d.URL = target.PipelineURL + t.Endpoint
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
	go func() {
		defer slot()
		s.sendWorkflow(context.WithoutCancel(ctx), d, *t.LeaseUntil)
	}()
}

func aceStepDispatch(payload, request map[string]any, model string) {
	// The legacy plugin handles text generation and omits newer reference options.
	// Carry only reviewed fields into the authenticated durable envelope.
	payload["model"] = model
	for _, field := range []string{"reference_audio", "reference_audio_url", "reference_mode", "cover_strength", "audio_cover_strength", "cover_noise_strength", "expand_prompt", "use_cot_caption"} {
		if value, ok := request[field]; ok {
			payload[field] = value
		}
	}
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
	if binaryMediaPlugin(t.PluginID) {
		return nil, true, s.completeBinaryExecution(ctx, t, c, e, raw)
	}
	var out struct {
		Status string
		Result durableMediaResult
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, true, domain.ErrConflict
	}
	if out.Status == "completed" {
		if err = out.Result.stage(ctx, exec, t.PluginID); err != nil {
			return nil, true, err
		}
	}
	return func(_ context.Context, r pluginrt.HTTPRequestInput, _ egress.RequestOptions) (pluginrt.HTTPResponseOutput, error) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL, "/v1/image-jobs/"+e.Request) {
			return pluginrt.HTTPResponseOutput{}, domain.ErrInvalidConfig
		}
		return pluginrt.HTTPResponseOutput{Status: 200, Body: string(raw)}, nil
	}, false, nil
}

func binaryCustomerFields(r domain.PortableMedia, plugin, model string) (string, map[string]any) {
	fields := map[string]any{"model": model, "duration_seconds": r.Duration}
	if plugin == "managed-video" {
		fields["width"], fields["height"], fields["variant"] = r.Width, r.Height, r.Mode
		return "video", fields
	}
	fields["audio_format"] = r.Format
	durationMS := r.DurationMS
	if durationMS <= 0 && r.Duration > 0 {
		durationMS = int64(math.Round(r.Duration * 1000))
	}
	// Strict white-label metadata whitelist: never forward upstream_repo, vae_repo, access_mode, or license governance fields.
	meta := map[string]any{}
	if r.COT != "" {
		meta["cot"] = r.COT
	}
	if r.ScoreStatus != "" {
		meta["score_status"] = r.ScoreStatus
	}
	if r.ABCScore != "" && (r.ScoreStatus == "" || r.ScoreStatus == "ready" || r.ScoreStatus == "truncated") {
		meta["abc_score"] = r.ABCScore
	}
	if durationMS > 0 {
		meta["duration_ms"] = durationMS
	}
	if r.SampleRate > 0 {
		meta["sample_rate"] = r.SampleRate
	}
	if r.Channels > 0 {
		meta["channels"] = r.Channels
	}
	if r.SeedUsed != nil {
		meta["seed_used"] = *r.SeedUsed
	}
	if len(meta) > 0 {
		fields["metadata"] = meta
	}
	return "audio", fields
}

func (s *Service) completeBinaryExecution(ctx context.Context, task domain.AsyncTask, storage *ops.S3Client, e store.Execution, raw []byte) error {
	var out struct {
		Status    string
		RequestID string `json:"request_id"`
		ErrorCode string `json:"error_code"`
		Result    domain.PortableMedia
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return domain.ErrConflict
	}
	if out.Status != "completed" {
		if task.PluginID == "managed-music" && task.Endpoint == "/v1/audio/music" {
			if out.ErrorCode == "" && e.Phase == "failed" {
				// A failed customer finalization can retry after the phase is persisted.
				// Re-read the original immutable failure before falling back to the generic code.
				if saved, err := storage.ExecutionObject(ctx, e.Key(), "result"); err == nil {
					var result struct {
						ErrorCode                string `json:"error_code"`
						RequestID                string `json:"request_id"`
						Status, Digest, Artifact string
					}
					if json.Unmarshal(saved, &result) == nil && result.Status == "failed" && result.Digest == e.Digest && result.Artifact == e.Artifact {
						out.RequestID, out.ErrorCode = result.RequestID, result.ErrorCode
					}
				} else if !errors.Is(err, domain.ErrNotFound) {
					return err
				}
			}
			if out.RequestID == e.Request && out.ErrorCode == "reference_processing_failed" {
				return s.finalizeFailed(ctx, task, out.ErrorCode, "reference transcription failed", 502)
			}
		}
		return s.finalizeFailed(ctx, task, "media_job_failed", "media request failed", 502)
	}
	if !s.nowFn().Before(task.TimeoutAt) {
		return s.finalizeFailed(ctx, task, "task_timeout", "execution deadline exceeded", 504)
	}
	mime, err := out.Result.ContentType(task.PluginID)
	if err != nil || s.media == nil || out.RequestID != e.Request || e.Request != task.RequestID || e.Owner != task.ID || e.Route != task.RouteID {
		return s.finalizeFailed(ctx, task, "media_result_invalid", "worker returned invalid media", 502)
	}
	route, err := s.store.GetRoute(ctx, task.RouteID)
	if err != nil {
		return err
	}
	if task.PluginID == "managed-music" && !out.Result.MatchesMusicModel(route.UpstreamModel) {
		return s.finalizeFailed(ctx, task, "media_result_invalid", "worker returned invalid media attribution", 502)
	}
	grant, err := storage.ExecutionMediaURL(e)
	if err != nil {
		return err
	}
	stageCtx, cancel := context.WithTimeout(ctx, pendingMediaStageTimeout)
	defer cancel()
	staged, err := s.media.StageFromURL(stageCtx, media.StageURLRequest{TaskID: task.ID, UserID: task.UserID,
		SourceURL: grant, ContentType: mime, MaxBytes: out.Result.Size,
		EgressOpts: egress.RequestOptions{Mode: domain.EgressDirect, ExtraSecrets: []string{grant}}})
	if err != nil && stageCtx.Err() != nil {
		return err
	}
	if err != nil || staged.Asset.SizeBytes != out.Result.Size || staged.Asset.SHA256 != out.Result.SHA256 {
		return s.finalizeFailed(ctx, task, "media_stage_failed", "failed to custody media output", 502)
	}
	kind, fields := binaryCustomerFields(out.Result, task.PluginID, task.ModelID)
	fields[kind] = map[string]any{"asset_id": staged.Asset.ID, "url": staged.SignedPath, "content_type": staged.Asset.ContentType,
		"size_bytes": staged.Asset.SizeBytes, "sha256": staged.Asset.SHA256}
	bundle, err := s.store.RoutePlugin(ctx, task.RouteID, task.PluginID)
	if err != nil {
		return err
	}
	if !s.nowFn().Before(task.TimeoutAt) {
		return s.finalizeFailed(ctx, task, "task_timeout", "execution deadline exceeded", 504)
	}
	usage := map[string]any{"calls": 1}
	if task.Modality == domain.ModalityAudio {
		audioMS := out.Result.DurationMS
		if audioMS <= 0 && out.Result.Duration > 0 {
			audioMS = int64(math.Round(out.Result.Duration * 1000))
		}
		if audioMS > 0 {
			usage["audio_ms"] = audioMS
		}
	}
	return s.finalizeCompleted(ctx, task, bundle, route.UpstreamModel, parseJSONObject(task.RequestJSON), fields, usage)
}

type durableImage struct {
	Data string `json:"b64_json"`
	Mime string `json:"mime_type"`
}

type durableMediaResult struct {
	Image        durableImage
	Layers, Data []durableImage
	Alpha        string `json:"alpha_png_b64"`
	Depth        string `json:"depth_png_b64"`
	Mask         string `json:"mask_png_b64"`
	Task         string
	Items        []json.RawMessage
}

func (r durableMediaResult) stage(ctx context.Context, exec *pluginrt.ExecutionContext, plugin string) error {
	var images []durableImage
	switch {
	case plugin == "workflow-image":
		if r.Image.Data == "" || r.Image.Mime != "image/png" {
			return domain.ErrConflict
		}
		images = []durableImage{r.Image}
	case r.Image.Data != "":
		images = []durableImage{r.Image}
	case len(r.Layers) > 0:
		images = r.Layers
	case len(r.Data) > 0:
		images = r.Data
	case r.Alpha != "" || r.Depth != "" || r.Mask != "":
		for _, data := range []string{r.Alpha, r.Depth, r.Mask} {
			if data != "" {
				images = []durableImage{{Data: data, Mime: "image/png"}}
				break
			}
		}
	case r.Task == "ocr" && r.Items != nil:
		// OCR results contain text and coordinates only.
	default:
		return domain.ErrConflict
	}
	if len(images) > 16 || len(images) > 0 && exec.MediaStager == nil {
		return domain.ErrMediaUnavailable
	}
	staged := make(map[durableImage]pluginrt.StageMediaOutput, len(images))
	for _, image := range images {
		if image.Mime == "" {
			image.Mime = "image/png"
		}
		if image.Data == "" || image.Mime != "image/png" && image.Mime != "image/jpeg" && image.Mime != "image/webp" {
			return domain.ErrConflict
		}
		if _, exists := staged[image]; !exists {
			out, err := exec.MediaStager(ctx, pluginrt.StageMediaInput{DataBase64: image.Data, ContentType: image.Mime}, exec.EgressOpts)
			if err != nil {
				return err
			}
			staged[image] = out
		}
	}
	exec.MediaStager = func(_ context.Context, in pluginrt.StageMediaInput, _ egress.RequestOptions) (pluginrt.StageMediaOutput, error) {
		out, ok := staged[durableImage{Data: in.DataBase64, Mime: in.ContentType}]
		if !ok || in.URL != "" {
			return pluginrt.StageMediaOutput{}, domain.ErrConflict
		}
		return out, nil
	}
	return nil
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
			if binaryMediaPlugin(b.Blueprint.PluginID) {
				if err = c.DeleteExecutionMedia(ctx, e); err != nil {
					return err
				}
			}
			if err = c.DeleteExecution(ctx, e.Key()); err == nil {
				err = s.store.CleanExecution(ctx, e.Request)
			}
		} else {
			var raw []byte
			raw, err = c.ObserveExecution(ctx, s.store, e)
			if err == nil && raw == nil && binaryMediaPlugin(b.Blueprint.PluginID) && now.Unix() > e.Deadline+60 {
				// DueExecutions only supplies cancelled or failed customer tasks here.
				// All signed writes have expired, including any orphaned media upload.
				err = s.store.RecordExecution(ctx, e, "failed", "", now.Unix())
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func pollLease(t domain.AsyncTask) *time.Time {
	if t.Status == domain.TaskSubmitting || (durableMediaPlugin(t.PluginID) && t.Status == domain.TaskInProgress) {
		return t.LeaseUntil
	}
	return nil
}

func (s *Service) dispatchManaged(ctx context.Context, task domain.AsyncTask, bundle domain.PluginBundle, c router.Candidate, slot func()) bool {
	if !durableMediaPlugin(task.PluginID) {
		return false
	}
	e, target, err := s.store.ManagedTarget(ctx, task.RouteID, "")
	if err != nil {
		defer slot()
		s.logger.Error("managed target lookup failed", "task", task.ID)
		return true
	}
	if !target.Durable() {
		return false
	}
	s.dispatchWorkflow(ctx, task, bundle, c, e, target, slot)
	return true
}
