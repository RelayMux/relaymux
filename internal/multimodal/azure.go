package multimodal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/router"
)

const azurePluginBase = "https://azure-adapter.invalid/v1"
const maxAzureMediaResponse = 20 << 20

func azurePluginAllows(id, endpoint string) bool {
	switch id {
	case "openai-images":
		return endpoint == "/v1/images/generations" || endpoint == "/v1/images/edits"
	case "openai-audio":
		return endpoint == "/v1/audio/speech" || endpoint == "/v1/audio/transcriptions" || endpoint == "/v1/audio/translations"
	default:
		return false
	}
}

func (s *Service) azurePluginContext(task domain.AsyncTask, p domain.Provider, model string, opts egress.RequestOptions) (pluginrt.ExecutionContext, error) {
	target, _, err := protocol.AzureMediaRequest(p, task.Endpoint, model)
	if err != nil {
		return pluginrt.ExecutionContext{}, err
	}
	expected := azurePluginBase + strings.TrimPrefix(task.Endpoint, "/v1")
	plainStager := pluginrt.DefaultMediaStager(s.media, task.ID, task.UserID)
	return pluginrt.ExecutionContext{
		EgressOpts: opts,
		HTTPExec: func(ctx context.Context, req pluginrt.HTTPRequestInput, _ egress.RequestOptions) (pluginrt.HTTPResponseOutput, error) {
			if req.Method != http.MethodPost || req.URL != expected || req.BodyBase64 != "" || task.Endpoint == "/v1/audio/speech" {
				return pluginrt.HTTPResponseOutput{}, domain.ErrUnsupportedProtocol
			}
			var fields map[string]any
			if err := json.Unmarshal([]byte(req.Body), &fields); err != nil || fields == nil {
				return pluginrt.HTTPResponseOutput{}, domain.ErrInvalidConfig
			}
			body, kind, err := azureMediaBody(p.OutboundProfile, task.Endpoint, model, fields)
			if err != nil {
				return pluginrt.HTTPResponseOutput{}, err
			}
			return s.azureMediaPOST(ctx, p, opts, target, kind, body)
		},
		MediaStager: func(ctx context.Context, input pluginrt.StageMediaInput, _ egress.RequestOptions) (pluginrt.StageMediaOutput, error) {
			if input.PostJSON == "" {
				// CDN and inline outputs use the normal unauthenticated custody path.
				return plainStager(ctx, input, opts)
			}
			if task.Endpoint != "/v1/audio/speech" || input.URL != expected ||
				!strings.HasPrefix(input.ContentType, "audio/") || len(input.PostJSON) > 1<<20 {
				return pluginrt.StageMediaOutput{}, domain.ErrInvalidConfig
			}
			var fields map[string]any
			if err := json.Unmarshal([]byte(input.PostJSON), &fields); err != nil || fields == nil {
				return pluginrt.StageMediaOutput{}, domain.ErrInvalidConfig
			}
			body, _, err := azureMediaBody(p.OutboundProfile, task.Endpoint, model, fields)
			if err != nil {
				return pluginrt.StageMediaOutput{}, err
			}
			post, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
			if err != nil {
				return pluginrt.StageMediaOutput{}, domain.ErrInvalidConfig
			}
			bound, err := s.egress.BindCloudRequest(post, p, opts)
			if err != nil {
				return pluginrt.StageMediaOutput{}, err
			}
			header := "Authorization"
			if post.Header.Get("api-key") != "" {
				header = "api-key"
			}
			staged, err := s.media.StageFromURL(ctx, media.StageURLRequest{
				TaskID: task.ID, UserID: task.UserID, SourceURL: target, ContentType: input.ContentType,
				PostJSON: string(body), AllowedOrigin: p.BaseURL, AuthHeader: post.Header.Get(header),
				AuthHeaderName: header, EgressOpts: bound,
			})
			if err != nil {
				return pluginrt.StageMediaOutput{}, domain.ErrMediaUnavailable
			}
			return pluginrt.StageMediaOutput{AssetID: staged.Asset.ID, URL: staged.SignedPath,
				ContentType: staged.Asset.ContentType, SizeBytes: staged.Asset.SizeBytes, SHA256: staged.Asset.SHA256}, nil
		},
	}, nil
}

func (s *Service) azureMediaPOST(ctx context.Context, p domain.Provider, opts egress.RequestOptions, target, kind string, body []byte) (pluginrt.HTTPResponseOutput, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return pluginrt.HTTPResponseOutput{}, domain.ErrInvalidConfig
	}
	req.Header.Set("Content-Type", kind)
	resp, err := s.egress.DoProvider(req, p, opts)
	if err != nil {
		return pluginrt.HTTPResponseOutput{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Upstream errors and headers may contain credentials or deployment names.
		return pluginrt.HTTPResponseOutput{Status: resp.StatusCode}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAzureMediaResponse+1))
	if err != nil || len(raw) > maxAzureMediaResponse || !json.Valid(raw) || !egress.CloudResponseGuard(p, resp.Request)(string(raw)) {
		return pluginrt.HTTPResponseOutput{}, domain.ErrMediaUnavailable
	}
	return pluginrt.HTTPResponseOutput{Status: resp.StatusCode, Body: string(raw)}, nil
}

func azureMediaBody(profile domain.OutboundProfile, endpoint, model string, fields map[string]any) ([]byte, string, error) {
	if profile.AzureDeploymentMode() {
		delete(fields, "model")
	} else {
		fields["model"] = profile.DeploymentModel(model)
	}
	switch endpoint {
	case "/v1/audio/transcriptions", "/v1/audio/translations":
		b64, _ := fields["file_base64"].(string)
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(data) == 0 {
			return nil, "", fmt.Errorf("%w: invalid Azure audio upload", domain.ErrInvalidConfig)
		}
		name := "audio.wav"
		switch http.DetectContentType(data) {
		case "audio/mpeg":
			name = "audio.mp3"
		case "application/ogg":
			name = "audio.ogg"
		case "video/mp4":
			name = "audio.m4a"
		case "video/webm":
			name = "audio.webm"
		}
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		part, err := form.CreateFormFile("file", name)
		if err != nil {
			return nil, "", err
		}
		if _, err = part.Write(data); err != nil {
			return nil, "", err
		}
		for _, field := range []string{"model", "language", "prompt", "response_format"} {
			if val, ok := fields[field].(string); ok && val != "" {
				if err := form.WriteField(field, val); err != nil {
					return nil, "", err
				}
			}
		}
		if err := form.Close(); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), form.FormDataContentType(), nil
	default:
		out, err := json.Marshal(fields)
		return out, "application/json", err
	}
}

func (s *Service) submitAzureImageEdit(ctx context.Context, task domain.AsyncTask, cand router.Candidate, payload map[string]any, opts egress.RequestOptions) (pluginrt.SubmitResult, error) {
	target, _, err := protocol.AzureMediaRequest(cand.Provider, task.Endpoint, cand.Route.UpstreamModel)
	if err != nil {
		return pluginrt.SubmitResult{}, err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	p := cand.Provider.OutboundProfile
	if !p.AzureDeploymentMode() {
		if err := form.WriteField("model", p.DeploymentModel(cand.Route.UpstreamModel)); err != nil {
			return pluginrt.SubmitResult{}, err
		}
	}
	for _, key := range []string{"prompt", "size", "quality", "n", "output_format", "background", "input_fidelity"} {
		switch value := payload[key].(type) {
		case string:
			err = form.WriteField(key, value)
		case float64:
			err = form.WriteField(key, fmt.Sprint(value))
		}
		if err != nil {
			return pluginrt.SubmitResult{}, err
		}
	}
	images := payload["image"]
	if images == nil {
		images = payload["images"]
	}
	var refs []string
	switch value := images.(type) {
	case string:
		refs = []string{value}
	case []string:
		refs = value
	case []any:
		for _, raw := range value {
			ref, ok := raw.(string)
			if !ok {
				return pluginrt.SubmitResult{}, domain.ErrInvalidConfig
			}
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 || len(refs) > 14 {
		return pluginrt.SubmitResult{}, domain.ErrInvalidConfig
	}
	field := "image"
	if len(refs) > 1 {
		field = "image[]"
	}
	for _, ref := range refs {
		if err := s.azureImagePart(ctx, form, &body, field, ref, opts); err != nil {
			return pluginrt.SubmitResult{}, err
		}
	}
	if mask, ok := payload["mask"].(string); ok && mask != "" {
		if err := s.azureImagePart(ctx, form, &body, "mask", mask, opts); err != nil {
			return pluginrt.SubmitResult{}, err
		}
	}
	if err := form.Close(); err != nil {
		return pluginrt.SubmitResult{}, err
	}
	resp, err := s.azureMediaPOST(ctx, cand.Provider, opts, target, form.FormDataContentType(), body.Bytes())
	if err != nil || resp.Status < 200 || resp.Status >= 300 {
		return pluginrt.SubmitResult{}, domain.ErrMediaUnavailable
	}
	var imageResult struct {
		Created int64 `json:"created"`
		Data    []struct {
			URL    string `json:"url"`
			Base64 string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &imageResult); err != nil || len(imageResult.Data) == 0 || len(imageResult.Data) > 16 {
		return pluginrt.SubmitResult{}, domain.ErrMediaUnavailable
	}
	stage := pluginrt.DefaultMediaStager(s.media, task.ID, task.UserID)
	items := make([]map[string]any, 0, len(imageResult.Data))
	for _, item := range imageResult.Data {
		asset, err := stage(ctx, pluginrt.StageMediaInput{URL: item.URL, DataBase64: item.Base64, ContentType: "image/png"}, opts)
		if err != nil {
			return pluginrt.SubmitResult{}, domain.ErrMediaUnavailable
		}
		items = append(items, map[string]any{"asset_id": asset.AssetID, "url": asset.URL, "content_type": asset.ContentType})
	}
	return pluginrt.SubmitResult{Status: "completed",
		Result: map[string]any{"created": imageResult.Created, "model": task.ModelID, "data": items},
		Usage:  map[string]any{"images": len(items)}}, nil
}

func (s *Service) azureImagePart(ctx context.Context, form *multipart.Writer, body *bytes.Buffer, field, ref string, opts egress.RequestOptions) error {
	const maxUpload = 32 << 20
	var image []byte
	var err error
	if meta, raw, ok := strings.Cut(ref, ","); ok && strings.HasPrefix(meta, "data:image/") && strings.HasSuffix(meta, ";base64") {
		if base64.StdEncoding.DecodedLen(len(raw)) > maxUpload-body.Len() {
			return domain.ErrInvalidConfig
		}
		image, err = base64.StdEncoding.DecodeString(raw)
	} else {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
		if reqErr != nil || req.URL.User != nil || req.URL.Hostname() == "" || body.Len() >= maxUpload {
			return domain.ErrInvalidConfig
		}
		resp, doErr := s.egress.Do(req, opts)
		if doErr != nil {
			return domain.ErrMediaUnavailable
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return domain.ErrMediaUnavailable
		}
		image, err = io.ReadAll(io.LimitReader(resp.Body, int64(maxUpload-body.Len()+1)))
	}
	if err != nil || len(image) == 0 || len(image)+body.Len() > maxUpload {
		return domain.ErrInvalidConfig
	}
	var filename string
	switch http.DetectContentType(image) {
	case "image/png":
		filename = "input.png"
	case "image/jpeg":
		filename = "input.jpg"
	case "image/webp":
		filename = "input.webp"
	default:
		return domain.ErrInvalidConfig
	}
	part, err := form.CreateFormFile(field, filename)
	if err != nil {
		return err
	}
	_, err = part.Write(image)
	return err
}
