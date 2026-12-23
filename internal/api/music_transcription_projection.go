package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/multimodal"
)

func (s *Server) prepareAssetTranscription(
	w http.ResponseWriter,
	r *http.Request,
	reqID string,
	ac auth.AuthContext,
	s3Cfg domain.S3Config,
) (*preparedTranscriptionSubmit, *domain.AsyncTask) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxTranscriptionFormFieldBytes+1))
	_ = r.Body.Close()
	if err != nil || len(raw) == 0 || len(raw) > maxTranscriptionFormFieldBytes {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "valid JSON request body is required", reqID)
		return nil, nil
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "request body must be a JSON object", reqID)
		return nil, nil
	}
	for k := range body {
		switch k {
		case "model", "audio_asset_id", "output_formats", "webhook_url", "webhook_secret":
		default:
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "unsupported field "+k+" in transcription request", reqID)
			return nil, nil
		}
	}

	var modelID, assetID, webhookURL, webhookSecret string
	if rawModel, ok := body["model"]; ok {
		if err := json.Unmarshal(rawModel, &modelID); err != nil {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model must be a string", reqID)
			return nil, nil
		}
	}
	if rawAsset, ok := body["audio_asset_id"]; ok {
		if err := json.Unmarshal(rawAsset, &assetID); err != nil {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "audio_asset_id must be a string", reqID)
			return nil, nil
		}
	}
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "audio_asset_id is required for JSON requests", reqID)
		return nil, nil
	}
	if rawHook, ok := body["webhook_url"]; ok {
		_ = json.Unmarshal(rawHook, &webhookURL)
	}
	if rawSec, ok := body["webhook_secret"]; ok {
		_ = json.Unmarshal(rawSec, &webhookSecret)
	}

	model, caps, status, code, msg := s.validateTranscriptionModel(r.Context(), ac, modelID)
	if status != 0 {
		writeProtocolError(w, domain.ProtocolOpenAIChat, status, code, msg, reqID)
		return nil, nil
	}
	if !caps.SupportsInputType("asset") {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model does not support asset input", reqID)
		return nil, nil
	}

	var reqFormats []string
	explicitFormats := false
	if rawFmt, ok := body["output_formats"]; ok && strings.TrimSpace(string(rawFmt)) != "null" {
		explicitFormats = true
		if err := json.Unmarshal(rawFmt, &reqFormats); err != nil {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "output_formats must be a string array", reqID)
			return nil, nil
		}
	}
	outputFormats, fmtCode, fmtErr := caps.ValidateRequestedOutputFormats(reqFormats, explicitFormats)
	if fmtErr != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, fmtCode, fmtErr.Error(), reqID)
		return nil, nil
	}

	asset, _, err := s.media.InspectAssetForUser(r.Context(), assetID, ac.User.ID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusNotFound, "asset_not_found", "audio asset not found", reqID)
			return nil, nil
		}
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return nil, nil
	}
	maxStage := s3Cfg.MaxStageBytes
	if maxStage <= 0 {
		maxStage = 256 << 20
	}
	if asset.SizeBytes <= 0 {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusUnprocessableEntity, "audio_decode_failed", "referenced audio asset is empty", reqID)
		return nil, nil
	}
	if asset.SizeBytes > maxStage {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusRequestEntityTooLarge, "file_too_large", "referenced audio asset exceeds staging limit", reqID)
		return nil, nil
	}
	audioFmt := audioFormatFromContentType(asset.ContentType)
	if audioFmt == "" || !caps.SupportsAudioFormat(audioFmt) {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusUnsupportedMediaType, "unsupported_audio_format", "referenced audio asset format is not supported", reqID)
		return nil, nil
	}

	claim, err := buildTranscriptionClaim(ac.Key.ID, r.Header.Get("Idempotency-Key"), model.ID, outputFormats, "asset", asset.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return nil, nil
	}
	if prev, found, err := s.fullStore.LookupIdempotencyTask(r.Context(), claim); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different request payload", reqID)
			return nil, nil
		}
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return nil, nil
	} else if found {
		return nil, &prev
	}

	return &preparedTranscriptionSubmit{
		Model:         model,
		OutputFormats: outputFormats,
		Claim:         claim,
		WebhookURL:    webhookURL,
		WebhookSecret: webhookSecret,
		Payload: map[string]any{
			"input_type":         "asset",
			"audio_asset_id":     asset.ID,
			"input_content_type": asset.ContentType,
			"input_size_bytes":   asset.SizeBytes,
			"output_formats":     outputFormats,
		},
	}, nil
}

func (s *Server) ownedMusicTranscription(w http.ResponseWriter, r *http.Request, reqID string) (domain.AsyncTask, auth.AuthContext, bool) {
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return domain.AsyncTask{}, ac, false
	}
	task, err := s.fullStore.GetAsyncTask(r.Context(), r.PathValue("id"), false)
	if err != nil || task.UserID != ac.User.ID || task.Modality != domain.ModalityAudio || task.Endpoint != multimodal.MusicTranscriptionEndpoint {
		writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrNotFound, reqID)
		return domain.AsyncTask{}, ac, false
	}
	return task, ac, true
}

func (s *Server) handleGetMusicTranscription(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, ac, ok := s.ownedMusicTranscription(w, r, reqID)
	if !ok {
		return
	}
	s.writeProjectedTranscription(w, r, http.StatusOK, reqID, ac.User.ID, task)
}

func (s *Server) handleDeleteMusicTranscription(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, ac, ok := s.ownedMusicTranscription(w, r, reqID)
	if !ok {
		return
	}
	if task.Status == domain.TaskCompleted || task.Status == domain.TaskFailed {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "transcription_not_cancellable", "music transcription task already finished", reqID)
		return
	}
	if task.Status == domain.TaskCancelled {
		w.Header().Set("X-RelayMux-Request-Id", reqID)
		writeJSON(w, http.StatusOK, map[string]any{
			"id":      task.ID,
			"object":  "audio.music.transcription.deleted",
			"status":  string(domain.TaskCancelled),
			"deleted": true,
		})
		return
	}
	cancelled, err := s.multimodal.Cancel(r.Context(), task.ID, ac.User.ID, false)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	if cancelled.Status != domain.TaskCancelled {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "transcription_not_cancellable", "music transcription task already finished", reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      task.ID,
		"object":  "audio.music.transcription.deleted",
		"status":  string(domain.TaskCancelled),
		"deleted": true,
	})
}

func (s *Server) writeProjectedTranscription(w http.ResponseWriter, r *http.Request, status int, reqID, userID string, task domain.AsyncTask) {
	projected, err := s.projectMusicTranscriptionTask(r.Context(), r, userID, task)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, status, projected)
}

func (s *Server) projectMusicTranscriptionTask(ctx context.Context, r *http.Request, userID string, task domain.AsyncTask) (map[string]any, error) {
	view := multimodal.SanitizeTask(task)
	out := map[string]any{
		"id":         view.ID,
		"object":     "audio.music.transcription",
		"model":      view.Model,
		"status":     string(view.Status),
		"created_at": view.CreatedAt.Unix(),
	}
	if view.CompletedAt != nil {
		out["completed_at"] = view.CompletedAt.Unix()
	}

	reqMeta := map[string]any{}
	var reqObj map[string]any
	if json.Unmarshal([]byte(task.RequestJSON), &reqObj) == nil && reqObj != nil {
		if inType, ok := reqObj["input_type"].(string); ok && (inType == "upload" || inType == "asset") {
			reqMeta["input_type"] = inType
			if inType == "asset" {
				if aid, ok := reqObj["audio_asset_id"].(string); ok && strings.TrimSpace(aid) != "" {
					reqMeta["audio_asset_id"] = strings.TrimSpace(aid)
				}
			}
		}
	}

	if view.Status == domain.TaskFailed || view.Status == domain.TaskCancelled {
		code := strings.TrimSpace(view.ErrorCode)
		msg := strings.TrimSpace(view.ErrorMessage)
		if code == "" {
			if view.Status == domain.TaskCancelled {
				code = "task_cancelled"
			} else {
				code = "transcription_failed"
			}
		}
		if msg == "" {
			if view.Status == domain.TaskCancelled {
				msg = "music transcription cancelled"
			} else {
				msg = "music transcription failed"
			}
		}
		out["error"] = map[string]any{"code": code, "message": msg}
		if len(reqMeta) > 0 {
			out["metadata"] = reqMeta
		}
		return out, nil
	}

	if view.Status != domain.TaskCompleted {
		if len(reqMeta) > 0 {
			out["metadata"] = reqMeta
		}
		return out, nil
	}

	// Merge sanitized completion metadata from result_json.
	if srcMeta, ok := view.Result["metadata"].(map[string]any); ok {
		if durMS := extractPositiveInt64(srcMeta["duration_ms"]); durMS > 0 {
			reqMeta["duration_ms"] = durMS
		}
		if rev, ok := srcMeta["model_revision"].(string); ok && strings.TrimSpace(rev) != "" {
			reqMeta["model_revision"] = strings.TrimSpace(rev)
		}
		if fs, ok := srcMeta["format_status"].(map[string]any); ok && len(fs) > 0 {
			reqMeta["format_status"] = fs
		}
		if fe, ok := srcMeta["format_errors"].(map[string]any); ok && len(fe) > 0 {
			reqMeta["format_errors"] = fe
		}
		if partial, ok := srcMeta["partial"].(bool); ok {
			reqMeta["partial"] = partial
		} else {
			reqMeta["partial"] = false
		}
	}
	out["metadata"] = reqMeta

	signed, err := s.signTaskMediaAssets(ctx, userID, task.ID, s.portalSignedTTL(ctx))
	if err != nil {
		return nil, err
	}
	byID := make(map[string]signedTaskMedia, len(signed))
	for _, item := range signed {
		byID[item.ID] = item
	}

	baseURL := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(effectiveAPIBaseURL(s.resolveBrandForRequest(r), r)), "/"), "/v1")
	outputs := make([]map[string]any, 0, len(signed))
	rawOutputs, _ := view.Result["outputs"].([]any)
	used := make(map[string]bool, len(signed))
	for _, rawItem := range rawOutputs {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		aid, _ := item["asset_id"].(string)
		fresh, ok := byID[aid]
		if !ok {
			continue
		}
		used[aid] = true
		kind, _ := item["type"].(string)
		if kind == "" {
			kind = mediaOutputKind(fresh.ContentType)
		}
		ct := fresh.ContentType
		if kind == "abc" {
			ct = "text/plain; charset=utf-8"
		}
		outputs = append(outputs, map[string]any{
			"type":         kind,
			"asset_id":     fresh.ID,
			"content_type": ct,
			"url":          baseURL + fresh.SignedPath,
			"expires_at":   fresh.ExpiresUnix,
			"size_bytes":   fresh.SizeBytes,
			"sha256":       fresh.SHA256,
		})
	}
	for _, fresh := range signed {
		if used[fresh.ID] {
			continue
		}
		outputs = append(outputs, map[string]any{
			"type":         mediaOutputKind(fresh.ContentType),
			"asset_id":     fresh.ID,
			"content_type": fresh.ContentType,
			"url":          baseURL + fresh.SignedPath,
			"expires_at":   fresh.ExpiresUnix,
			"size_bytes":   fresh.SizeBytes,
			"sha256":       fresh.SHA256,
		})
	}

	if len(outputs) == 0 {
		hadAsset := len(rawOutputs) > 0
		if !hadAsset {
			if exists, err := s.fullStore.TaskHasAnyMediaAsset(ctx, userID, task.ID); err == nil && exists {
				hadAsset = true
			}
		}
		if hadAsset {
			out["media_expired"] = true
		}
		out["outputs"] = []map[string]any{}
	} else {
		out["outputs"] = outputs
	}
	return out, nil
}
