package multimodal

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/pluginrt"
)

const pendingMediaStageTimeout = 60 * time.Second

// stagePendingMedia streams large or protected upstream media outputs into S3/R2 custody
// outside the 5-second Goja hook interrupt window, using the same provider egress options
// and strict same-origin bearer authentication when requested.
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
	out := make(map[string]any, len(result)+len(items))
	for k, v := range result {
		out[k] = v
	}

	ioCtx, cancel := context.WithTimeout(ctx, pendingMediaStageTimeout)
	defer cancel()

	for _, item := range items {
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
		if strings.EqualFold(strings.TrimSpace(item.AuthMode), "provider_bearer") {
			if strings.TrimSpace(prov.APIKey) != "" {
				req.AuthHeader = "Bearer " + strings.TrimSpace(prov.APIKey)
			}
			req.AllowedOrigin = prov.BaseURL
		}

		staged, err := s.media.StageFromURL(ioCtx, req)
		if err != nil {
			return nil, err
		}
		key := strings.TrimSpace(item.ResultKey)
		if key == "" {
			key = "media"
		}
		out[key] = map[string]any{
			"asset_id":     staged.Asset.ID,
			"url":          staged.SignedPath,
			"content_type": staged.Asset.ContentType,
			"size_bytes":   staged.Asset.SizeBytes,
			"sha256":       staged.Asset.SHA256,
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
