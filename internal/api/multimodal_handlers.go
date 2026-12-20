package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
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
	r.Body = http.MaxBytesReader(w, r.Body, maxMultimodalBodyBytes)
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

	if err := validateMultimodalMedia(r.Context(), endpoint, payload); err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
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
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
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
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return nil, domain.ErrInvalidConfig
		}
		out := map[string]any{}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
			for k, vals := range r.MultipartForm.Value {
				if len(vals) > 0 {
					out[k] = vals[0]
				}
			}
			if err := readMultimodalImageParts(r, out); err != nil {
				return nil, err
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

func readMultimodalImageParts(r *http.Request, out map[string]any) error {
	form := r.MultipartForm.File
	imgs := append(append([]*multipart.FileHeader(nil), form["image"]...), form["image[]"]...)
	if len(imgs) > 14 {
		return domain.ErrInvalidConfig
	}
	if len(imgs) > 0 {
		inputs := make([]string, 0, len(imgs))
		for _, h := range imgs {
			uri, err := imageFileDataURI(h)
			if err != nil {
				return err
			}
			inputs = append(inputs, uri)
		}
		out["image"] = inputs
	}
	for _, name := range []string{"mask", "input_reference"} {
		if len(form[name]) > 1 {
			return domain.ErrInvalidConfig
		}
		if len(form[name]) == 1 {
			uri, err := imageFileDataURI(form[name][0])
			if err != nil {
				return err
			}
			out[name] = uri
		}
	}
	return nil
}

func imageFileDataURI(h *multipart.FileHeader) (string, error) {
	f, err := h.Open()
	if err != nil {
		return "", domain.ErrInvalidConfig
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxMultimodalBodyBytes+1))
	if err != nil || len(raw) > maxMultimodalBodyBytes {
		return "", domain.ErrInvalidConfig
	}
	kind := http.DetectContentType(raw)
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
	default:
		return "", domain.ErrInvalidConfig
	}
}

func validateMultimodalMedia(ctx context.Context, endpoint string, payload map[string]any) error {
	if endpoint != "/v1/audio/generations" && endpoint != "/v1/images/edits" && endpoint != "/v1/videos" {
		return nil
	}
	if endpoint == "/v1/audio/generations" {
		content, ok := payload["content"].([]any)
		if !ok || len(content) == 0 || len(content) > 64 {
			return domain.ErrInvalidConfig
		}
		for _, item := range content {
			if b, ok := item.(map[string]any); !ok || len(b) == 0 {
				return domain.ErrInvalidConfig
			}
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	checked := make(map[string]bool)
	return walkMediaReferences(checkCtx, payload, false, checked, 0)
}

func walkMediaReferences(ctx context.Context, v any, reference bool, checked map[string]bool, depth int) error {
	if depth > 32 {
		return domain.ErrInvalidConfig
	}
	switch value := v.(type) {
	case map[string]any:
		for k, child := range value {
			key := strings.ToLower(k)
			isRef := key == "url" || key == "image" || key == "images" || key == "mask" || key == "input_reference" ||
				(strings.HasSuffix(key, "_url") && key != "webhook_url")
			if err := walkMediaReferences(ctx, child, isRef, checked, depth+1); err != nil {
				return err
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
