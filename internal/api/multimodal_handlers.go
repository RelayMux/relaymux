package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

const maxMultimodalBodyBytes = 32 << 20 // 32 MiB (supports audio uploads)

func (s *Server) handleImagesGenerations(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityImage, "/v1/images/generations", false)
}

func (s *Server) handleVideosCreate(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityVideo, "/v1/videos", true)
}

func (s *Server) handleAudioSpeech(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityAudio, "/v1/audio/speech", false)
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
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}

	// 2. Parse JSON or multipart/form-data request payload safely.
	payload, err := parseMultimodalPayload(r)
	if err != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", err.Error(), reqID)
		return
	}
	modelID, _ := payload["model"].(string)
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model is required", reqID)
		return
	}

	// 3. Unified catalog lookup & AccessTier ∩ KeyScope enforcement (whitelist_only ignores bare "*").
	model, err := s.fullStore.GetModel(r.Context(), modelID)
	if err != nil || !model.Enabled {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusNotFound, "model_not_found", "requested model is not available", reqID)
		return
	}
	if model.Modality != expectedModality {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model modality does not match endpoint", reqID)
		return
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusForbidden, "model_not_allowed", "key or access tier is not permitted to invoke this model", reqID)
		return
	}

	// 4. Rate limit & concurrency check (honoring bypass_rate_limits).
	lease, err := s.ratelimit.Acquire(ac.User.ID, ac.Limits, ac.Key)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	defer lease.Release()

	claim, err := store.NewRequestClaim(ac.Key.ID, endpoint, r.Header.Get("Idempotency-Key"), payload)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	webhookURL, _ := payload["webhook_url"].(string)
	webhookSecret, _ := payload["webhook_secret"].(string)
	preferAsync := defaultAsync
	if v, ok := payload["async"].(bool); ok {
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
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	if res.FundingSource != "" {
		w.Header().Set("X-RelayMux-Funding-Source", res.FundingSource)
	}
	if res.WalletFallbackNotice {
		w.Header().Set("X-RelayMux-Billing-Notice", "subscription_overage_wallet")
	}
	if res.Async {
		writeJSON(w, http.StatusAccepted, res.Task)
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
	views := make([]multimodal.CustomerTaskView, 0, len(tasks))
	for _, t := range tasks {
		views = append(views, multimodal.SanitizeTask(t))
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
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, multimodal.SanitizeTask(task))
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
		if err := r.ParseMultipartForm(maxMultimodalBodyBytes); err != nil {
			return nil, err
		}
		out := map[string]any{}
		if r.MultipartForm != nil {
			for k, vals := range r.MultipartForm.Value {
				if len(vals) > 0 {
					out[k] = vals[0]
				}
			}
			if file, _, err := r.FormFile("file"); err == nil {
				defer func() { _ = file.Close() }()
				raw, readErr := io.ReadAll(io.LimitReader(file, maxMultimodalBodyBytes))
				if readErr != nil {
					return nil, readErr
				}
				out["file_base64"] = base64.StdEncoding.EncodeToString(raw)
			}
		}
		return out, nil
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
	if err := json.Unmarshal(rawBody, &out); err != nil || out == nil {
		return nil, domain.ErrInvalidConfig
	}
	return out, nil
}
