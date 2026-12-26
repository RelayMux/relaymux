package multimodal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/pluginrt"
)

func (s *Service) logMediaStageFailure(ctx context.Context, task domain.AsyncTask, upstream time.Duration, err error) {
	var stage *media.StageError
	if !errors.As(err, &stage) {
		return
	}
	s.logger.WarnContext(ctx, "media staging failed",
		"request_id", task.RequestID,
		"task_id", task.ID,
		"asset_id", stage.AssetID,
		"phase", stage.Phase,
		"error_category", stage.Category,
		"upstream_ms", upstream.Milliseconds(),
		"download_ms", stage.DownloadMS,
		"upload_ms", stage.UploadMS,
		"mark_ready_ms", stage.MarkReadyMS,
		"http_status", stage.HTTPStatus,
		"attempts", stage.Attempts,
		"cleanup_pending", stage.CleanupPending,
	)
}

// ResultAssetID retrieves the internal custody reference for a single media result.
func ResultAssetID(result map[string]any, key string) string {
	asset, _ := result[key].(map[string]any)
	id, _ := asset["asset_id"].(string)
	return id
}

// stagePendingMedia streams large or protected upstream media outputs into S3/R2 custody
// outside the 5-second Goja hook interrupt window, using the same provider egress options
// and strict same-origin bearer authentication when requested.
// Each artifact is timed independently inside internal/media (< stagingGrace), bounded by ctx.
func (s *Service) stagePendingMedia(
	ctx context.Context,
	task domain.AsyncTask,
	prov domain.Provider,
	egressOpts egress.RequestOptions,
	result map[string]any,
	items []pluginrt.PendingMediaItem,
) (map[string]any, error) {
	if len(items) == 0 {
		return result, nil
	}
	if s.media == nil {
		return nil, domain.ErrMediaUnavailable
	}
	if len(items) > 64 {
		return nil, fmt.Errorf("%w: too many media artifacts", domain.ErrPluginError)
	}
	out := make(map[string]any, len(result)+len(items))
	for k, v := range result {
		out[k] = v
	}

	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sourceURL := strings.TrimSpace(item.URL)
		if sourceURL == "" {
			return nil, fmt.Errorf("%w: pending_media url is empty", domain.ErrPluginError)
		}
		req := media.StageURLRequest{
			TaskID:       task.ID,
			UserID:       task.UserID,
			SourceURL:    sourceURL,
			ContentType:  item.ContentType,
			FilenameHint: item.FilenameHint,
			EgressOpts:   egressOpts,
			MaxBytes:     item.MaxBytes,
		}
		if err := pluginrt.ConfigureMediaAuth(&req, pluginrt.ProviderConfig{BaseURL: prov.BaseURL, APIKey: prov.APIKey}, item.AuthMode, item.AuthHeaderName); err != nil {
			return nil, err
		}

		var staged media.StagedAsset
		var err error
		outKind, _ := item.Metadata["type"].(string)
		if task.Endpoint == MusicTranscriptionEndpoint && strings.EqualFold(strings.TrimSpace(outKind), "analysis") {
			staged, err = s.stageTranscriptionAnalysis(ctx, task, req)
		} else {
			staged, err = s.media.StageFromURL(ctx, req)
		}
		if err != nil {
			return nil, err
		}
		err = pluginrt.AddPendingAsset(out, item, pluginrt.StageMediaOutput{
			AssetID: staged.Asset.ID, URL: staged.SignedPath, ContentType: staged.Asset.ContentType,
			SizeBytes: staged.Asset.SizeBytes, SHA256: staged.Asset.SHA256,
		})
		if err != nil {
			return nil, err
		}
	}

	if err := pluginrt.ValidateNoUpstreamLeak(out, pluginrt.ProviderConfig{
		BaseURL: prov.BaseURL,
		APIKey:  prov.APIKey,
	}); err != nil {
		return nil, err
	}
	return out, nil
}
