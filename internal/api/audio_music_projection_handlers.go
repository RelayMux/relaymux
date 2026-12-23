package api

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/multimodal"
)

// signedTaskMedia holds a freshly HMAC-signed media asset descriptor for a task.
type signedTaskMedia struct {
	ID          string
	ContentType string
	SizeBytes   int64
	SHA256      string
	SignedPath  string
	ExpiresUnix int64
}

// signTaskMediaAssets re-signs all owner-scoped, non-expired ready media assets for one task.
func (s *Server) signTaskMediaAssets(ctx context.Context, userID, taskID string, ttl time.Duration) ([]signedTaskMedia, error) {
	assets, err := s.fullStore.ListMediaAssetsByTask(ctx, userID, taskID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	items := make([]signedTaskMedia, 0, len(assets))
	for _, a := range assets {
		signedPath, expUnix := s.media.SignPath(a.ID, ttl)
		items = append(items, signedTaskMedia{
			ID:          a.ID,
			ContentType: a.ContentType,
			SizeBytes:   a.SizeBytes,
			SHA256:      a.SHA256,
			SignedPath:  signedPath,
			ExpiresUnix: expUnix,
		})
	}
	return items, nil
}

func mediaOutputKind(contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case strings.HasPrefix(ct, "audio/"):
		return "audio"
	case strings.HasPrefix(ct, "video/"):
		return "video"
	case strings.HasPrefix(ct, "image/"):
		return "image"
	default:
		return "file"
	}
}

func buildAbsoluteMediaOutputs(baseURL string, assets []signedTaskMedia) []map[string]any {
	base := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(baseURL), "/"), "/v1")
	out := make([]map[string]any, 0, len(assets))
	for _, a := range assets {
		out = append(out, map[string]any{
			"type":         mediaOutputKind(a.ContentType),
			"asset_id":     a.ID,
			"url":          base + a.SignedPath,
			"expires_at":   a.ExpiresUnix,
			"content_type": a.ContentType,
			"size_bytes":   a.SizeBytes,
			"sha256":       a.SHA256,
		})
	}
	return out
}

func extractMediaAssetIDFromPath(raw string) string {
	const prefix = "/v1/media/"
	if !strings.HasPrefix(raw, prefix) {
		return ""
	}
	rest := raw[len(prefix):]
	if idx := strings.IndexAny(rest, "?#/"); idx >= 0 {
		rest = rest[:idx]
	}
	return strings.TrimSpace(rest)
}

// refreshResultMediaPaths updates /v1/media/{id} URLs inside a task's result map in place
// with fresh relative signatures (keeping backward compatibility with /v1/tasks/{id} clients)
// and strips dead URLs for retention-expired assets. Returns true if any media reference was seen.
func refreshResultMediaPaths(v any, byID map[string]signedTaskMedia) bool {
	switch node := v.(type) {
	case map[string]any:
		sawMedia := false
		assetID, _ := node["asset_id"].(string)
		urlStr, hasURL := node["url"].(string)
		if assetID == "" && hasURL {
			assetID = extractMediaAssetIDFromPath(urlStr)
		}
		if assetID != "" && (hasURL || node["asset_id"] != nil) {
			sawMedia = true
			if fresh, ok := byID[assetID]; ok {
				node["url"] = fresh.SignedPath
				node["expires_at"] = fresh.ExpiresUnix
			} else {
				delete(node, "url")
				delete(node, "expires_at")
			}
		}
		for _, child := range node {
			if refreshResultMediaPaths(child, byID) {
				sawMedia = true
			}
		}
		return sawMedia
	case []any:
		sawMedia := false
		for _, child := range node {
			if refreshResultMediaPaths(child, byID) {
				sawMedia = true
			}
		}
		return sawMedia
	default:
		return false
	}
}

func (s *Server) projectTaskViewWithFreshMedia(ctx context.Context, r *http.Request, userID string, t domain.AsyncTask) (map[string]any, error) {
	base := multimodal.SanitizeTask(t)
	out := map[string]any{
		"id":         base.ID,
		"status":     base.Status,
		"model":      base.Model,
		"modality":   base.Modality,
		"created_at": base.CreatedAt,
		"updated_at": base.UpdatedAt,
	}
	if base.ErrorCode != "" {
		out["error_code"] = base.ErrorCode
	}
	if base.ErrorMessage != "" {
		out["error_message"] = base.ErrorMessage
	}
	if base.CompletedAt != nil {
		out["completed_at"] = base.CompletedAt
	}

	if base.Status == domain.TaskCompleted {
		signed, err := s.signTaskMediaAssets(ctx, userID, t.ID, s.portalSignedTTL(ctx))
		if err != nil {
			return nil, err
		}
		byID := make(map[string]signedTaskMedia, len(signed))
		for _, item := range signed {
			byID[item.ID] = item
		}
		sawMediaRef := false
		if base.Result != nil {
			sawMediaRef = refreshResultMediaPaths(base.Result, byID)
		}
		if len(signed) > 0 {
			baseURL := effectiveAPIBaseURL(s.resolveBrandForRequest(r), r)
			outputs := buildAbsoluteMediaOutputs(baseURL, signed)
			if t.Endpoint == multimodal.MusicTranscriptionEndpoint && base.Result != nil {
				if rawOuts, ok := base.Result["outputs"].([]any); ok && len(rawOuts) > 0 {
					typeByID := map[string]string{}
					for _, rawItem := range rawOuts {
						if m, ok := rawItem.(map[string]any); ok {
							if aid, _ := m["asset_id"].(string); aid != "" {
								if kind, _ := m["type"].(string); kind != "" {
									typeByID[aid] = kind
								}
							}
						}
					}
					for _, o := range outputs {
						if aid, _ := o["asset_id"].(string); typeByID[aid] != "" {
							o["type"] = typeByID[aid]
						}
					}
				}
			}
			out["url"] = outputs[0]["url"]
			out["url_expires_at"] = signed[0].ExpiresUnix
			out["outputs"] = outputs
		} else {
			hadAsset := sawMediaRef
			if !hadAsset {
				if exists, err := s.fullStore.TaskHasAnyMediaAsset(ctx, userID, t.ID); err == nil && exists {
					hadAsset = true
				}
			}
			if hadAsset {
				out["media_expired"] = true
				out["outputs"] = []map[string]any{}
			}
		}
	}

	if len(base.Result) > 0 {
		out["result"] = base.Result
	}
	return out, nil
}

func (s *Server) ownedAudioMusic(w http.ResponseWriter, r *http.Request, reqID string) (domain.AsyncTask, auth.AuthContext, bool) {
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return domain.AsyncTask{}, ac, false
	}
	task, err := s.fullStore.GetAsyncTask(r.Context(), r.PathValue("id"), false)
	if err != nil || task.UserID != ac.User.ID || task.Modality != domain.ModalityAudio || task.Endpoint != "/v1/audio/music" {
		writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrNotFound, reqID)
		return domain.AsyncTask{}, ac, false
	}
	return task, ac, true
}

func (s *Server) handleGetAudioMusic(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, ac, ok := s.ownedAudioMusic(w, r, reqID)
	if !ok {
		return
	}
	projected, err := s.projectAudioMusicTask(r.Context(), r, ac.User.ID, multimodal.SanitizeTask(task))
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, projected)
}

func (s *Server) handleDeleteAudioMusic(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, ac, ok := s.ownedAudioMusic(w, r, reqID)
	if !ok {
		return
	}
	if task.Status == domain.TaskCompleted || task.Status == domain.TaskFailed {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "music_not_cancellable", "music task already finished", reqID)
		return
	}
	if task.Status == domain.TaskCancelled {
		w.Header().Set("X-RelayMux-Request-Id", reqID)
		writeJSON(w, http.StatusOK, map[string]any{
			"id":      task.ID,
			"object":  "audio.music.deleted",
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
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "music_not_cancellable", "music task already finished", reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      task.ID,
		"object":  "audio.music.deleted",
		"status":  string(domain.TaskCancelled),
		"deleted": true,
	})
}

func sanitizeMusicMetadata(result map[string]any) map[string]any {
	if result == nil {
		return nil
	}
	meta := map[string]any{}
	src, _ := result["metadata"].(map[string]any)

	if cot, ok := src["cot"].(string); ok && (cot == "full" || cot == "melody" || cot == "off") {
		meta["cot"] = cot
	}
	scoreStatus, _ := src["score_status"].(string)
	switch scoreStatus {
	case "ready", "disabled", "missing", "truncated", "invalid":
		meta["score_status"] = scoreStatus
	default:
		scoreStatus = ""
	}
	abc, _ := src["abc_score"].(string)
	if abc == "" {
		abc, _ = result["abc_score"].(string)
	}
	if abc != "" && (scoreStatus == "" || scoreStatus == "ready" || scoreStatus == "truncated") {
		meta["abc_score"] = abc
	}
	durMS := extractPositiveInt64(src["duration_ms"])
	if durMS <= 0 {
		durMS = extractPositiveInt64(result["duration_ms"])
	}
	if durMS <= 0 {
		if sec, ok := result["duration_seconds"].(float64); ok && !math.IsNaN(sec) && !math.IsInf(sec, 0) && sec > 0 {
			durMS = int64(math.Round(sec * 1000))
		}
	}
	if durMS > 0 {
		meta["duration_ms"] = durMS
	}
	if sr := extractPositiveInt64(src["sample_rate"]); sr > 0 {
		meta["sample_rate"] = sr
	}
	if ch := extractPositiveInt64(src["channels"]); ch > 0 {
		meta["channels"] = ch
	}
	if seed, ok := extractNonNegativeInt64(src["seed_used"]); ok {
		meta["seed_used"] = seed
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

func extractPositiveInt64(v any) int64 {
	if n, ok := extractNonNegativeInt64(v); ok && n > 0 {
		return n
	}
	return 0
}

func extractNonNegativeInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 0 {
			return int64(math.Round(x)), true
		}
	case int:
		if x >= 0 {
			return int64(x), true
		}
	case int64:
		if x >= 0 {
			return x, true
		}
	}
	return 0, false
}

func mimeForAudioFormat(fmtName string) string {
	switch strings.ToLower(strings.TrimSpace(fmtName)) {
	case "wav":
		return "audio/wav"
	case "flac":
		return "audio/flac"
	case "mp3":
		return "audio/mpeg"
	default:
		return ""
	}
}

func (s *Server) projectAudioMusicTask(ctx context.Context, r *http.Request, userID string, task multimodal.CustomerTaskView) (map[string]any, error) {
	out := map[string]any{
		"id":         task.ID,
		"object":     "audio.music",
		"model":      task.Model,
		"status":     string(task.Status),
		"created_at": task.CreatedAt.Unix(),
	}
	if task.CompletedAt != nil {
		out["completed_at"] = task.CompletedAt.Unix()
	}

	if task.Status == domain.TaskFailed || task.Status == domain.TaskCancelled {
		code := strings.TrimSpace(task.ErrorCode)
		msg := strings.TrimSpace(task.ErrorMessage)
		if code == "" {
			if task.Status == domain.TaskCancelled {
				code = "task_cancelled"
			} else {
				code = "media_job_failed"
			}
		}
		if msg == "" {
			if task.Status == domain.TaskCancelled {
				msg = "music task cancelled"
			} else {
				msg = "music generation failed"
			}
		}
		out["error"] = map[string]any{"code": code, "message": msg}
		return out, nil
	}

	if task.Status != domain.TaskCompleted {
		return out, nil
	}

	audioFmt, _ := task.Result["audio_format"].(string)
	mimeType := mimeForAudioFormat(audioFmt)
	if audioObj, ok := task.Result["audio"].(map[string]any); ok {
		if ct, ok := audioObj["content_type"].(string); ok && strings.TrimSpace(ct) != "" {
			mimeType = strings.TrimSpace(ct)
		}
	}
	if audioFmt != "" {
		out["audio_format"] = audioFmt
	}
	if dur, ok := task.Result["duration_seconds"].(float64); ok && !math.IsNaN(dur) && !math.IsInf(dur, 0) && dur > 0 {
		out["duration_seconds"] = dur
	}

	signed, err := s.signTaskMediaAssets(ctx, userID, task.ID, s.portalSignedTTL(ctx))
	if err != nil {
		return nil, err
	}
	if len(signed) > 0 {
		if mimeType == "" {
			mimeType = signed[0].ContentType
		}
		baseURL := effectiveAPIBaseURL(s.resolveBrandForRequest(r), r)
		outputs := buildAbsoluteMediaOutputs(baseURL, signed)
		out["url"] = outputs[0]["url"]
		out["url_expires_at"] = signed[0].ExpiresUnix
		out["outputs"] = outputs
	} else {
		out["media_expired"] = true
		out["outputs"] = []map[string]any{}
	}
	if mimeType != "" {
		out["mime_type"] = mimeType
	}
	if meta := sanitizeMusicMetadata(task.Result); len(meta) > 0 {
		out["metadata"] = meta
	}
	return out, nil
}
