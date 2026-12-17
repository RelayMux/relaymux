package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/multimodal"
)

type portalMediaItem struct {
	ID          string    `json:"id"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	URL         string    `json:"url"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type portalTaskView struct {
	ID           string                 `json:"id"`
	Status       domain.AsyncTaskStatus `json:"status"`
	Model        string                 `json:"model"`
	Modality     domain.Modality        `json:"modality"`
	Result       map[string]any         `json:"result,omitempty"`
	ErrorCode    string                 `json:"error_code,omitempty"`
	ErrorMessage string                 `json:"error_message,omitempty"`
	CreatedAt    time.Time              `json:"created_at"`
	UpdatedAt    time.Time              `json:"updated_at"`
	CompletedAt  *time.Time             `json:"completed_at,omitempty"`
	DurationMs   int64                  `json:"duration_ms"`
	Media        []portalMediaItem      `json:"media"`
}

var portalForbiddenKeyRe = regexp.MustCompile(`(?i)(provider|upstream|cost|route|proxy|margin|storage_key|webhook_url|webhook_secret|token_hash|csrf_token|code_hash|supplier)`)

func (s *Server) handlePortalListTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := sessionUser(ctx)
	limit, err := parseQueryInt(r, "limit", 50)
	if err != nil || limit < 1 || limit > 200 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "limit must be between 1 and 200", "")
		return
	}
	filter, errMsg := parseAsyncTaskFilter(r, limit)
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	filtered, err := s.fullStore.ListUserAsyncTasksFiltered(ctx, u.ID, filter, time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	tasks := make([]domain.AsyncTask, 0, len(filtered))
	for _, item := range filtered {
		tasks = append(tasks, item.AsyncTask)
	}
	views, err := s.buildPortalTaskViews(ctx, u.ID, tasks)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"data": views})
}

func (s *Server) handlePortalGetTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := sessionUser(ctx)
	task, err := s.fullStore.GetAsyncTask(ctx, r.PathValue("id"), false)
	if err != nil || task.UserID != u.ID {
		writeDomainError(w, "", domain.ErrNotFound, "")
		return
	}
	view, err := s.buildPortalTaskView(ctx, u.ID, task, s.portalSignedTTL(ctx))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handlePortalCancelTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := sessionUser(ctx)
	task, err := s.multimodal.Cancel(ctx, r.PathValue("id"), u.ID, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	view, err := s.buildPortalTaskView(ctx, u.ID, task, s.portalSignedTTL(ctx))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) buildPortalTaskViews(ctx context.Context, userID string, tasks []domain.AsyncTask) ([]portalTaskView, error) {
	ttl := s.portalSignedTTL(ctx)
	views := make([]portalTaskView, 0, len(tasks))
	for _, t := range tasks {
		view, err := s.buildPortalTaskView(ctx, userID, t, ttl)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *Server) buildPortalTaskView(ctx context.Context, userID string, t domain.AsyncTask, signedTTL time.Duration) (portalTaskView, error) {
	base := multimodal.SanitizeTask(t)
	if base.Result != nil {
		if cleaned, ok := sanitizePortalResult(base.Result).(map[string]any); ok && len(cleaned) > 0 {
			base.Result = cleaned
		} else {
			base.Result = nil
		}
	}
	assets, err := s.fullStore.ListMediaAssetsByTask(ctx, userID, t.ID, time.Now().UTC())
	if err != nil {
		return portalTaskView{}, err
	}
	media := make([]portalMediaItem, 0, len(assets))
	for _, a := range assets {
		signedURL, expUnix := s.media.SignPath(a.ID, signedTTL)
		media = append(media, portalMediaItem{
			ID:          a.ID,
			ContentType: a.ContentType,
			SizeBytes:   a.SizeBytes,
			URL:         signedURL,
			ExpiresAt:   time.Unix(expUnix, 0).UTC(),
		})
	}
	return portalTaskView{
		ID:           base.ID,
		Status:       base.Status,
		Model:        base.Model,
		Modality:     base.Modality,
		Result:       base.Result,
		ErrorCode:    base.ErrorCode,
		ErrorMessage: base.ErrorMessage,
		CreatedAt:    base.CreatedAt,
		UpdatedAt:    base.UpdatedAt,
		CompletedAt:  base.CompletedAt,
		DurationMs:   domain.TaskDurationMs(t, time.Now().UTC()),
		Media:        media,
	}, nil
}

func (s *Server) portalSignedTTL(ctx context.Context) time.Duration {
	cfg, err := s.fullStore.MediaS3Settings(ctx, false)
	if err != nil || cfg.SignedURLTTLSec <= 0 {
		return 15 * time.Minute
	}
	return time.Duration(cfg.SignedURLTTLSec) * time.Second
}

// sanitizePortalResult recursively drops internal keys and stale URL fields from task results;
// customers receive freshly signed URLs exclusively through portalTaskView.Media.
func sanitizePortalResult(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, child := range x {
			lk := strings.ToLower(strings.TrimSpace(k))
			if portalForbiddenKeyRe.MatchString(k) || lk == "url" || strings.HasSuffix(lk, "_url") || lk == "signed_path" {
				continue
			}
			out[k] = sanitizePortalResult(child)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, child := range x {
			out[i] = sanitizePortalResult(child)
		}
		return out
	default:
		return v
	}
}
