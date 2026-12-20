package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/multimodal"
)

func (s *Server) ownedVideo(w http.ResponseWriter, r *http.Request, reqID string) (domain.AsyncTask, auth.AuthContext, bool) {
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return domain.AsyncTask{}, ac, false
	}
	task, err := s.fullStore.GetAsyncTask(r.Context(), r.PathValue("id"), false)
	if err != nil || task.UserID != ac.User.ID || task.Modality != domain.ModalityVideo || task.Endpoint != "/v1/videos" {
		writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrNotFound, reqID)
		return domain.AsyncTask{}, ac, false
	}
	return task, ac, true
}

func (s *Server) handleGetVideo(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, _, ok := s.ownedVideo(w, r, reqID)
	if !ok {
		return
	}
	var submitted map[string]any
	_ = json.Unmarshal([]byte(task.RequestJSON), &submitted)
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, projectVideo(multimodal.SanitizeTask(task), submitted))
}

func (s *Server) handleVideoContent(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, ac, ok := s.ownedVideo(w, r, reqID)
	if !ok {
		return
	}
	if r.URL.Query().Get("variant") != "" && r.URL.Query().Get("variant") != "video" {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "unsupported_variant", "only video content is available", reqID)
		return
	}
	if task.Status != domain.TaskCompleted {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "video_not_ready", "video content is unavailable", reqID)
		return
	}
	result := multimodal.SanitizeTask(task).Result
	s.writeOwnedMedia(w, r, reqID, multimodal.ResultAssetID(result, "video"), ac.User.ID, task.ID, "video/")
}

func (s *Server) handleDeleteVideo(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	task, ac, ok := s.ownedVideo(w, r, reqID)
	if !ok {
		return
	}
	cancelled, err := s.multimodal.Cancel(r.Context(), task.ID, ac.User.ID, false, true)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	if cancelled.Status != domain.TaskCancelled {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "video_not_cancellable", "video task already finished", reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, map[string]any{"id": task.ID, "object": "video.deleted", "deleted": true})
}

func projectVideo(task multimodal.CustomerTaskView, submitted map[string]any) map[string]any {
	status, progress := "queued", 0
	switch task.Status {
	case domain.TaskSubmitting, domain.TaskInProgress:
		status = "in_progress"
	case domain.TaskCompleted:
		status, progress = "completed", 100
	case domain.TaskFailed, domain.TaskCancelled:
		status = "failed"
	}
	out := map[string]any{
		"id": task.ID, "object": "video", "model": task.Model,
		"status": status, "progress": progress, "created_at": task.CreatedAt.Unix(),
	}
	if task.CompletedAt != nil && task.Status == domain.TaskCompleted {
		out["completed_at"] = task.CompletedAt.Unix()
	}
	if status == "failed" {
		code := "video_failed"
		if task.Status == domain.TaskCancelled {
			code = "video_cancelled"
		}
		out["error"] = map[string]string{"code": code, "message": "video generation did not complete"}
	}
	for _, key := range []string{"seconds", "size"} {
		if val, ok := submitted[key].(string); ok {
			out[key] = val
		}
		if val, ok := task.Result[key].(string); ok {
			out[key] = val
		}
	}
	if video, ok := task.Result["video"].(map[string]any); ok {
		if seconds, ok := video["duration_sec"].(float64); ok && seconds > 0 {
			out["seconds"] = strconv.FormatFloat(seconds, 'f', -1, 64)
		}
	}
	return out
}
