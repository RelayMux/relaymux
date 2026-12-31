package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

const maxMultimodalBodyBytes = 32 << 20 // 32 MiB (supports audio uploads)

func (s *Server) handleImagesGenerations(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityImage, "/v1/images/generations", false)
}

func (s *Server) handleImagesEdits(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityImage, "/v1/images/edits", false)
}

func (s *Server) handleVideosCreate(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityVideo, "/v1/videos", true)
}

func (s *Server) handleVideosDubbing(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityVideo, "/v1/videos/dubbing", true)
}

func (s *Server) handleAudioTranscriptions(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityAudio, "/v1/audio/transcriptions", false)
}

func (s *Server) handleAudioMusic(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityAudio, "/v1/audio/music", true)
}

func (s *Server) handleMultimodalSubmit(w http.ResponseWriter, r *http.Request, expectedModality domain.Modality, endpoint string, defaultAsync bool) {
	reqID := newRequestID()

	// 1. Keyless 401 probe guard executes BEFORE parsing body or looking up catalog.
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}

	// 2. Parse JSON or multipart/form-data request payload safely.
	r.Body = http.MaxBytesReader(w, r.Body, maxMultimodalBodyBytes)
	payload, err := parseMultimodalPayload(r)
	if err != nil {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", err.Error(), reqID)
		return
	}
	modelID, _ := payload["model"].(string)
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model is required", reqID)
		return
	}

	// 3. Unified catalog lookup & AccessTier ∩ KeyScope enforcement (whitelist_only ignores bare "*").
	model, err := s.fullStore.GetModel(r.Context(), modelID)
	if err != nil || !model.Enabled {
		s.runtimeOps.RecordRequestOutcome(http.StatusNotFound, 0)
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusNotFound, "model_not_found", "requested model is not available", reqID)
		return
	}
	if model.Modality != expectedModality {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model modality does not match endpoint", reqID)
		return
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		s.runtimeOps.RecordRequestOutcome(http.StatusForbidden, 0)
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusForbidden, "model_not_allowed", "key or access tier is not permitted to invoke this model", reqID)
		return
	}

	// 4. Rate limit & concurrency check (honoring model policy & bypass_rate_limits).
	lease, _, _, err := s.acquireModelRateLimit(r.Context(), ac, model, 0)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	defer lease.Release()

	if err := validateMultimodalMedia(r.Context(), endpoint, payload); err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}

	if isTranscription(endpoint) {
		format, _ := payload["response_format"].(string)
		switch format {
		case "", "json", "verbose_json", "text":
		default:
			writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrInvalidConfig, reqID)
			return
		}
	}
	claim, err := store.NewRequestClaim(ac.Key.ID, endpoint, r.Header.Get("Idempotency-Key"), payload)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	webhookURL, _ := payload["webhook_url"].(string)
	webhookSecret, _ := payload["webhook_secret"].(string)
	preferAsync := defaultAsync
	if v, ok := payload["async"].(bool); ok && endpoint != "/v1/audio/generations" {
		preferAsync = v
	}
	delete(payload, "webhook_url")
	delete(payload, "webhook_secret")

	sessionHash := router.ExtractSessionHash(r.Header, "", "", ac.Key.ID)
	zone := strings.TrimSpace(r.Header.Get("X-RelayMux-Zone"))

	res, err := s.multimodal.Submit(r.Context(), multimodal.SubmitRequest{
		Claim:         claim,
		RequestID:     reqID,
		Auth:          ac,
		Model:         model,
		Endpoint:      endpoint,
		Zone:          zone,
		SessionHash:   sessionHash,
		Payload:       payload,
		WebhookURL:    webhookURL,
		WebhookSecret: webhookSecret,
		PreferAsync:   preferAsync,
	})
	if errors.Is(err, domain.ErrConflict) && claim.Key != "" {
		var prev domain.AsyncTask
		prev, err = s.fullStore.PreviousTask(r.Context(), claim)
		if err == nil {
			reqID = prev.RequestID
			res = multimodal.SubmitResponse{Async: true, Task: multimodal.SanitizeTask(prev)}
		}
	}
	if err != nil {
		s.recordEarlyStatusFailure(r.Context(), model, reqID, err)
		s.recordDataPlaneDomainErr(r.Context(), err, true)
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	s.runtimeOps.RecordRequestOutcome(http.StatusOK, 0)
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	if endpoint == "/v1/audio/speech" {
		w.Header().Add("Vary", "Accept")
	}
	if res.FundingSource != "" {
		w.Header().Set("X-RelayMux-Funding-Source", res.FundingSource)
	}
	if res.WalletFallbackNotice {
		w.Header().Set("X-RelayMux-Billing-Notice", "subscription_overage_wallet")
	}
	if res.Async {
		if endpoint == "/v1/videos" {
			writeJSON(w, http.StatusAccepted, projectVideo(res.Task, payload))
			return
		}
		if endpoint == "/v1/audio/music" {
			projected, pErr := s.projectAudioMusicTask(r.Context(), r, ac.User.ID, res.Task)
			if pErr != nil {
				writeDomainError(w, domain.ProtocolOpenAIChat, pErr, reqID)
				return
			}
			writeJSON(w, http.StatusAccepted, projected)
			return
		}
		writeJSON(w, http.StatusAccepted, res.Task)
		return
	}
	if endpoint == "/v1/videos" {
		writeJSON(w, http.StatusOK, projectVideo(res.Task, payload))
		return
	}
	if endpoint == "/v1/audio/speech" && !wantsSpeechJSON(r) {
		s.writeOwnedMedia(w, r, reqID, res.AudioAssetID, ac.User.ID, res.Task.ID, "audio/")
		return
	}
	if isTranscription(endpoint) && len(res.Result) > 0 {
		writeTranscription(w, payload, res.Result)
		return
	}
	if len(res.Result) > 0 {
		writeJSON(w, http.StatusOK, res.Result)
		return
	}
	writeJSON(w, http.StatusOK, res.Task)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	tasks, err := s.fullStore.ListAsyncTasks(r.Context(), ac.User.ID, statusFilter, limit)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	views := make([]map[string]any, 0, len(tasks))
	for _, t := range tasks {
		view, vErr := s.projectTaskViewWithFreshMedia(r.Context(), r, ac.User.ID, t)
		if vErr != nil {
			writeDomainError(w, domain.ProtocolOpenAIChat, vErr, reqID)
			return
		}
		views = append(views, view)
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": views})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	task, err := s.fullStore.GetAsyncTask(r.Context(), r.PathValue("id"), false)
	if err != nil || task.UserID != ac.User.ID {
		writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrNotFound, reqID)
		return
	}
	view, err := s.projectTaskViewWithFreshMedia(r.Context(), r, ac.User.ID, task)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	task, err := s.multimodal.Cancel(r.Context(), r.PathValue("id"), ac.User.ID, false)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, multimodal.SanitizeTask(task))
}

func parseMultimodalPayload(r *http.Request) (map[string]any, error) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		return parseMediaMultipart(r)
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxMultimodalBodyBytes+1))
	_ = r.Body.Close()
	if err != nil || len(rawBody) == 0 {
		return nil, domain.ErrInvalidConfig
	}
	if int64(len(rawBody)) > maxMultimodalBodyBytes {
		return nil, domain.ErrInvalidConfig
	}
	var out map[string]any
	if err := json.Unmarshal(rawBody, &out); err != nil || out == nil || out["_multipart"] != nil {
		return nil, domain.ErrInvalidConfig
	}
	return out, nil
}

func validateMultimodalMedia(ctx context.Context, endpoint string, payload map[string]any) error {
	if endpoint != "/v1/audio/generations" && endpoint != "/v1/images/edits" && endpoint != "/v1/videos" && endpoint != "/v1/videos/dubbing" && endpoint != "/v1/audio/music" && !isTranscription(endpoint) {
		return nil
	}
	if endpoint == "/v1/audio/music" {
		if err := validateAudioMusicInstrumental(payload); err != nil {
			return err
		}
	}
	if endpoint == "/v1/audio/generations" {
		if value, exists := payload["content"]; exists {
			content, ok := value.([]any)
			if !ok || len(content) == 0 || len(content) > 64 {
				return domain.ErrInvalidConfig
			}
			for _, item := range content {
				if b, ok := item.(map[string]any); !ok || len(b) == 0 {
					return domain.ErrInvalidConfig
				}
			}
		} else {
			prompt, _ := payload["prompt"].(string)
			input, _ := payload["input"].(string)
			text, _ := payload["text"].(string)
			task, _ := payload["task_type"].(string)
			if strings.TrimSpace(prompt+input+text) == "" && task != "voice_cloning" {
				return domain.ErrInvalidConfig
			}
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	checked := make(map[string]bool)
	return walkMediaReferences(checkCtx, payload, false, checked, 0)
}

func validateAudioMusicInstrumental(payload map[string]any) error {
	rawInst, hasInst := payload["instrumental"]
	rawAlias, hasAlias := payload["is_instrumental"]
	var instVal, aliasVal bool
	if hasInst && rawInst != nil {
		b, ok := rawInst.(bool)
		if !ok {
			return domain.ErrInvalidConfig
		}
		instVal = b
	} else {
		hasInst = false
	}
	if hasAlias && rawAlias != nil {
		b, ok := rawAlias.(bool)
		if !ok {
			return domain.ErrInvalidConfig
		}
		aliasVal = b
	} else {
		hasAlias = false
	}
	if hasInst && hasAlias && instVal != aliasVal {
		return domain.ErrInvalidConfig
	}
	return nil
}

func walkMediaReferences(ctx context.Context, v any, reference bool, checked map[string]bool, depth int) error {
	if depth > 32 {
		return domain.ErrInvalidConfig
	}
	switch value := v.(type) {
	case map[string]any:
		for k, child := range value {
			if err := walkMediaReferences(ctx, child, isMediaReferenceField(k), checked, depth+1); err != nil {
				return err
			}
		}
	case pluginrt.MultipartInput:
		// The top-level payload contains only the first value of a repeated form field.
		for key, values := range value.Fields {
			if !isMediaReferenceField(key) {
				continue
			}
			for _, raw := range values {
				if err := validateMediaReference(ctx, raw, checked); err != nil {
					return err
				}
			}
		}
	case []any:
		for _, child := range value {
			if err := walkMediaReferences(ctx, child, reference, checked, depth+1); err != nil {
				return err
			}
		}
	case string:
		if reference {
			return validateMediaReference(ctx, value, checked)
		}
	}
	return nil
}

func isMediaReferenceField(key string) bool {
	key = strings.TrimSuffix(strings.ToLower(key), "[]")
	switch key {
	case "url", "image", "images", "mask", "input_reference", "first_frame_image", "last_frame_image",
		"image_tail", "image_list", "video_list", "reference_urls", "reference_images", "reference_videos", "reference_audios":
		return true
	}
	return strings.HasSuffix(key, "_url") && key != "webhook_url"
}

func validateMediaReference(ctx context.Context, raw string, checked map[string]bool) error {
	if head, body, ok := strings.Cut(raw, ","); ok && strings.HasPrefix(head, "data:") {
		if (strings.HasPrefix(head, "data:image/") || strings.HasPrefix(head, "data:audio/") || strings.HasPrefix(head, "data:video/")) &&
			strings.HasSuffix(head, ";base64") {
			n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(body)))
			if err == nil && n > 0 {
				return nil
			}
		}
		return domain.ErrInvalidConfig
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(raw, "\\ \r\n\t") {
		return domain.ErrInvalidConfig
	}
	if port := u.Port(); port != "" && !(u.Scheme == "https" && port == "443") && !(u.Scheme == "http" && port == "80") {
		return domain.ErrInvalidConfig
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if checked[host] {
		return nil
	}
	if len(checked) >= 16 {
		return domain.ErrInvalidConfig
	}
	policy := egress.SSRFPolicy{}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" || policy.CheckAddr(addr) != nil {
			return domain.ErrInvalidConfig
		}
	} else {
		last := host[strings.LastIndex(host, ".")+1:]
		if !strings.Contains(host, ".") || last == "" || last[0] < 'a' || last[0] > 'z' ||
			last == "localhost" || last == "local" || last == "internal" || strings.ContainsAny(host, "%:") {
			return domain.ErrInvalidConfig
		}
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
		if err != nil || len(addrs) == 0 {
			return domain.ErrInvalidConfig
		}
		for _, addr := range addrs {
			if policy.CheckAddr(addr) != nil {
				return domain.ErrInvalidConfig
			}
		}
	}
	checked[host] = true
	return nil
}
