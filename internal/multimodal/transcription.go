package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
)

const (
	MusicTranscriptionEndpoint        = "/v1/audio/music/transcriptions"
	maxTranscriptionSubmitRespBytes   = 1 << 20
	staleTranscriptionInputCutoffTime = 2 * time.Hour
)

// sanitizeTranscriptionPluginPayload strips private S3 keys before entering the Goja JS sandbox.
func sanitizeTranscriptionPluginPayload(payload map[string]any) map[string]any {
	out := make(map[string]any, len(payload))
	for k, v := range payload {
		if k == "input_storage_key" {
			continue
		}
		out[k] = v
	}
	return out
}

// transcriptionSubmitHTTPExec intercepts the adapter's same-origin POST to
// /v1/audio/music/transcriptions and streams the audio input directly from private S3/R2
// into a multipart/form-data upload to the upstream provider. Neither S3 credentials nor
// audio bytes ever cross into the Goja JS runtime.
func (s *Service) transcriptionSubmitHTTPExec(
	task domain.AsyncTask,
	cand router.Candidate,
	fullPayload map[string]any,
	opts egress.RequestOptions,
) pluginrt.HTTPExecutor {
	expectedURL := strings.TrimRight(strings.TrimSpace(cand.Provider.BaseURL), "/") + MusicTranscriptionEndpoint
	return func(ctx context.Context, req pluginrt.HTTPRequestInput, _ egress.RequestOptions) (pluginrt.HTTPResponseOutput, error) {
		if !strings.EqualFold(strings.TrimSpace(req.Method), http.MethodPost) || strings.TrimSpace(req.URL) != expectedURL {
			return pluginrt.HTTPResponseOutput{}, fmt.Errorf("%w: transcription submit must POST to provider endpoint", domain.ErrEgressBlocked)
		}
		if s.media == nil {
			return pluginrt.HTTPResponseOutput{}, domain.ErrMediaUnavailable
		}

		inputType, _ := fullPayload["input_type"].(string)
		var (
			audioBody   io.ReadCloser
			contentType string
		)
		switch inputType {
		case "upload":
			storageKey, _ := fullPayload["input_storage_key"].(string)
			stream, err := s.media.OpenTransientInput(ctx, storageKey)
			if err != nil {
				return pluginrt.HTTPResponseOutput{}, err
			}
			audioBody = stream.Body
			contentType, _ = fullPayload["input_content_type"].(string)
			if strings.TrimSpace(contentType) == "" {
				contentType = stream.ContentType
			}
		case "asset":
			assetID, _ := fullPayload["audio_asset_id"].(string)
			opened, err := s.media.OpenAssetForUser(ctx, assetID, task.UserID)
			if errors.Is(err, domain.ErrNotFound) {
				return pluginrt.HTTPResponseOutput{
					Status: http.StatusNotFound,
					Body:   `{"error":{"code":"asset_not_found","message":"referenced audio asset is no longer available"}}`,
				}, nil
			}
			if err != nil {
				return pluginrt.HTTPResponseOutput{}, err
			}
			audioBody = opened.Stream.Body
			contentType = opened.ContentType
		default:
			return pluginrt.HTTPResponseOutput{}, fmt.Errorf("%w: unsupported transcription input_type", domain.ErrInvalidConfig)
		}
		defer func() { _ = audioBody.Close() }()

		contentType = strings.TrimSpace(contentType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		filename := canonicalTranscriptionFilename(contentType)

		var outFormatsJSON string
		if rawFormats, ok := fullPayload["output_formats"]; ok && rawFormats != nil {
			if b, err := json.Marshal(rawFormats); err == nil {
				outFormatsJSON = string(b)
			}
		}

		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		formCT := mw.FormDataContentType()

		go func() {
			var writeErr error
			defer func() {
				if closeErr := mw.Close(); writeErr == nil {
					writeErr = closeErr
				}
				_ = pw.CloseWithError(writeErr)
			}()
			if err := mw.WriteField("model", cand.Route.UpstreamModel); err != nil {
				writeErr = err
				return
			}
			if outFormatsJSON != "" {
				if err := mw.WriteField("output_formats", outFormatsJSON); err != nil {
					writeErr = err
					return
				}
			}
			hdr := make(textproto.MIMEHeader)
			hdr.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{
				"name":     "file",
				"filename": filename,
			}))
			hdr.Set("Content-Type", contentType)
			part, err := mw.CreatePart(hdr)
			if err != nil {
				writeErr = err
				return
			}
			if _, err := io.Copy(part, audioBody); err != nil {
				writeErr = err
				return
			}
		}()

		upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, expectedURL, pr)
		if err != nil {
			_ = pr.Close()
			return pluginrt.HTTPResponseOutput{}, err
		}
		for k, v := range cand.Provider.ExtraHeaders {
			upReq.Header.Set(k, v)
		}
		if strings.TrimSpace(cand.Provider.APIKey) != "" {
			upReq.Header.Set("Authorization", "Bearer "+cand.Provider.APIKey)
		}
		upReq.Header.Set("Content-Type", formCT)

		resp, err := s.egress.Do(upReq, opts)
		_ = pr.Close()
		if err != nil {
			return pluginrt.HTTPResponseOutput{}, err
		}
		defer func() { _ = resp.Body.Close() }()

		rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscriptionSubmitRespBytes+1))
		if err != nil {
			return pluginrt.HTTPResponseOutput{}, fmt.Errorf("%w: read transcription submit response failed", domain.ErrPluginError)
		}
		if int64(len(rawResp)) > maxTranscriptionSubmitRespBytes {
			return pluginrt.HTTPResponseOutput{}, fmt.Errorf("%w: transcription submit response exceeded limit", domain.ErrPluginError)
		}
		outHeaders := make(map[string]string, len(resp.Header))
		for k, vals := range resp.Header {
			if len(vals) > 0 {
				outHeaders[strings.ToLower(k)] = vals[0]
			}
		}
		return pluginrt.HTTPResponseOutput{
			Status:  resp.StatusCode,
			Headers: outHeaders,
			Body:    string(rawResp),
		}, nil
	}
}

func canonicalTranscriptionFilename(contentType string) string {
	base := strings.ToLower(strings.TrimSpace(contentType))
	if semi := strings.IndexByte(base, ';'); semi >= 0 {
		base = strings.TrimSpace(base[:semi])
	}
	switch base {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "input.wav"
	case "audio/flac", "audio/x-flac":
		return "input.flac"
	case "audio/mpeg", "audio/mp3":
		return "input.mp3"
	default:
		return "input.audio"
	}
}

// cleanupTranscriptionInput deletes a transient upload input from S3 once the task reaches
// any terminal state. Referenced customer assets (input_type == "asset") are never touched.
func (s *Service) cleanupTranscriptionInput(ctx context.Context, task domain.AsyncTask) {
	if s.media == nil || task.Endpoint != MusicTranscriptionEndpoint {
		return
	}
	req := parseJSONObject(task.RequestJSON)
	inputType, _ := req["input_type"].(string)
	storageKey, _ := req["input_storage_key"].(string)
	if inputType != "upload" || strings.TrimSpace(storageKey) == "" {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.media.DeleteTransientInput(cleanCtx, storageKey); err == nil {
		_ = s.store.ClearTaskTransientInputKey(cleanCtx, task.ID)
	}
}

// SweepStaleTranscriptionInputs reclaims transient S3 inputs left behind by crashed or terminal tasks.
func (s *Service) SweepStaleTranscriptionInputs(ctx context.Context) int {
	if s.media == nil {
		return 0
	}
	tasks, err := s.store.ListStaleTranscriptionInputTasks(ctx, s.nowFn().Add(-staleTranscriptionInputCutoffTime), 50)
	if err != nil || len(tasks) == 0 {
		return 0
	}
	cleaned := 0
	for _, task := range tasks {
		req := parseJSONObject(task.RequestJSON)
		inputType, _ := req["input_type"].(string)
		storageKey, _ := req["input_storage_key"].(string)
		if inputType != "upload" || strings.TrimSpace(storageKey) == "" {
			_ = s.store.ClearTaskTransientInputKey(ctx, task.ID)
			continue
		}
		if err := s.media.DeleteTransientInput(ctx, storageKey); err == nil {
			_ = s.store.ClearTaskTransientInputKey(ctx, task.ID)
			cleaned++
		}
	}
	return cleaned
}

const maxTranscriptionAnalysisBytes = 16 << 20 // 16 MiB

// stageTranscriptionAnalysis fetches upstream analysis.json under the same egress/auth policy,
// rewrites task_id and model to RelayMux's public identifiers so upstream job IDs never leak
// into customer-facing JSON artifacts, and stages the clean payload into private S3 custody.
func (s *Service) stageTranscriptionAnalysis(ctx context.Context, task domain.AsyncTask, req media.StageURLRequest) (media.StagedAsset, error) {
	if s.egress == nil || s.media == nil {
		return media.StagedAsset{}, domain.ErrMediaUnavailable
	}
	itemCtx, cancelItem := context.WithTimeout(ctx, media.MaxItemStageTime)
	defer cancelItem()
	parsedSrc, err := url.Parse(strings.TrimSpace(req.SourceURL))
	if err != nil || parsedSrc.Scheme == "" || parsedSrc.Host == "" {
		return media.StagedAsset{}, fmt.Errorf("%w: invalid analysis source URL", domain.ErrPluginError)
	}
	httpReq, err := http.NewRequestWithContext(itemCtx, http.MethodGet, parsedSrc.String(), nil)
	if err != nil {
		return media.StagedAsset{}, err
	}
	if strings.TrimSpace(req.AuthHeader) != "" {
		allow := true
		if strings.TrimSpace(req.AllowedOrigin) != "" {
			if originURL, oErr := url.Parse(req.AllowedOrigin); oErr != nil ||
				!strings.EqualFold(originURL.Scheme, parsedSrc.Scheme) ||
				!strings.EqualFold(originURL.Host, parsedSrc.Host) {
				allow = false
			}
		}
		if allow {
			hdrName := strings.TrimSpace(req.AuthHeaderName)
			if hdrName == "" {
				hdrName = "Authorization"
			}
			httpReq.Header.Set(hdrName, req.AuthHeader)
		}
	}
	egressOpts := req.EgressOpts
	if egressOpts.ResponseHeaderTimeout <= 0 {
		egressOpts.ResponseHeaderTimeout = 30 * time.Second
	}
	resp, err := s.egress.Do(httpReq, egressOpts)
	if err != nil {
		return media.StagedAsset{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return media.StagedAsset{}, fmt.Errorf("%w: upstream analysis returned %d", domain.ErrPluginError, resp.StatusCode)
	}
	limit := req.MaxBytes
	if limit <= 0 || limit > maxTranscriptionAnalysisBytes {
		limit = maxTranscriptionAnalysisBytes
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return media.StagedAsset{}, err
	}
	if int64(len(raw)) > limit {
		return media.StagedAsset{}, fmt.Errorf("%w: analysis.json exceeded size limit", domain.ErrPluginError)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return media.StagedAsset{}, fmt.Errorf("%w: analysis.json is not a valid JSON object", domain.ErrPluginError)
	}
	doc["task_id"] = task.ID
	doc["model"] = task.ModelID
	cleanBytes, err := json.Marshal(doc)
	if err != nil {
		return media.StagedAsset{}, err
	}
	cleanBytes = append(cleanBytes, '\n')
	return s.media.StageBytes(itemCtx, media.StageBytesRequest{
		TaskID:      task.ID,
		UserID:      task.UserID,
		Data:        cleanBytes,
		ContentType: "application/json",
	})
}
