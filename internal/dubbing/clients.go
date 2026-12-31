package dubbing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Concrete HTTP Worker Clients (video-dub-media + tts-indextts25 / tts-voxcpm2)
// ---------------------------------------------------------------------------

// HTTPMediaClient talks to a deployed video-dub-media Modal worker using Bearer auth.
type HTTPMediaClient struct {
	BaseURL      string
	BearerToken  string
	PollInterval time.Duration
	HTTPClient   *http.Client
}

func NewHTTPMediaClient(baseURL, bearerToken string, client *http.Client) *HTTPMediaClient {
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &HTTPMediaClient{
		BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		BearerToken:  strings.TrimSpace(bearerToken),
		PollInterval: 2 * time.Second,
		HTTPClient:   client,
	}
}

func (c *HTTPMediaClient) UploadInput(ctx context.Context, filename, contentType string, data []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/inputs", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	req.Header.Set("Content-Type", contentType)
	if filename != "" {
		req.Header.Set("X-Filename", filename)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("POST /v1/inputs failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.URI == "" {
		return "", fmt.Errorf("invalid /v1/inputs response: %s", string(body))
	}
	return out.URI, nil
}

func (c *HTTPMediaClient) Prep(ctx context.Context, req PrepRequest) (PrepResult, error) {
	payload := map[string]any{"action": "prep"}
	if req.SourceVideoURI != "" {
		payload["source_video_uri"] = req.SourceVideoURI
	}
	if req.SourceVideoB64 != "" {
		payload["source_video_b64"] = req.SourceVideoB64
	}
	if req.SourceLanguage != "" {
		payload["source_language"] = req.SourceLanguage
	}
	if req.MaxSpeakers > 0 {
		payload["max_speakers"] = req.MaxSpeakers
	}
	jobID, err := c.submitDubbing(ctx, payload)
	if err != nil {
		return PrepResult{}, err
	}
	rawRec, err := c.pollDubbingUntilDone(ctx, jobID)
	if err != nil {
		return PrepResult{}, err
	}
	var parsed struct {
		Prep PrepResult `json:"prep"`
	}
	if err := json.Unmarshal(rawRec, &parsed); err != nil {
		return PrepResult{}, fmt.Errorf("decode prep manifest: %w", err)
	}
	if parsed.Prep.PrepJobID == "" {
		parsed.Prep.PrepJobID = jobID
	}
	return parsed.Prep, nil
}

func (c *HTTPMediaClient) Mix(ctx context.Context, req MixRequest) (MixResult, error) {
	payload := map[string]any{
		"action":          "mix",
		"prep_job_id":     req.PrepJobID,
		"dubbed_segments": req.DubbedSegments,
		"emit_srt":        req.EmitSRT,
	}
	if req.DuckingDB != 0 {
		payload["ducking_db"] = req.DuckingDB
	}
	if req.TargetLUFS != 0 {
		payload["target_lufs"] = req.TargetLUFS
	}
	if req.MaxAtempo != 0 {
		payload["max_atempo"] = req.MaxAtempo
	}
	jobID, err := c.submitDubbing(ctx, payload)
	if err != nil {
		return MixResult{}, err
	}
	rawRec, err := c.pollDubbingUntilDone(ctx, jobID)
	if err != nil {
		return MixResult{}, err
	}
	var parsed struct {
		DurationMS   int    `json:"duration_ms"`
		VideoURL     string `json:"video_url"`
		SubtitlesURL string `json:"subtitles_url"`
		Mix          struct {
			MaxAbsDriftMS int             `json:"max_abs_drift_ms"`
			AllFitSlot    bool            `json:"all_fit_slot"`
			Slots         []MixSlotReport `json:"slots"`
		} `json:"mix"`
		Metadata struct {
			MaxAbsDriftMS int             `json:"max_abs_drift_ms"`
			AllFitSlot    bool            `json:"all_fit_slot"`
			Slots         []MixSlotReport `json:"slots"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rawRec, &parsed); err != nil {
		return MixResult{}, fmt.Errorf("decode mix result: %w", err)
	}
	maxDrift := parsed.Mix.MaxAbsDriftMS
	allFit := parsed.Mix.AllFitSlot
	slots := parsed.Mix.Slots
	if len(slots) == 0 && len(parsed.Metadata.Slots) > 0 {
		maxDrift = parsed.Metadata.MaxAbsDriftMS
		allFit = parsed.Metadata.AllFitSlot
		slots = parsed.Metadata.Slots
	}
	contentPath := parsed.VideoURL
	if contentPath == "" {
		contentPath = "/v1/videos/dubbing/" + jobID + "/content"
	}
	return MixResult{
		MixJobID:      jobID,
		DurationMS:    parsed.DurationMS,
		MaxAbsDriftMS: maxDrift,
		AllFitSlot:    allFit,
		Slots:         slots,
		ContentPath:   contentPath,
		SubtitlesPath: parsed.SubtitlesURL,
	}, nil
}

func (c *HTTPMediaClient) FetchAsset(ctx context.Context, prepJobID, assetName string) ([]byte, error) {
	return c.getBytes(ctx, "/v1/videos/dubbing/"+prepJobID+"/assets/"+assetName, 32<<20)
}

func (c *HTTPMediaClient) FetchOutputVideo(ctx context.Context, mixJobID string) ([]byte, error) {
	return c.getBytes(ctx, "/v1/videos/dubbing/"+mixJobID+"/content", 256<<20)
}

func (c *HTTPMediaClient) FetchSubtitles(ctx context.Context, mixJobID string) (string, error) {
	b, err := c.getBytes(ctx, "/v1/videos/dubbing/"+mixJobID+"/subtitles", 4<<20)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (c *HTTPMediaClient) submitDubbing(ctx context.Context, payload map[string]any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/videos/dubbing", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("POST /v1/videos/dubbing failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" {
		return "", fmt.Errorf("missing job id in dubbing submit response: %s", string(body))
	}
	return out.ID, nil
}

func (c *HTTPMediaClient) pollDubbingUntilDone(ctx context.Context, jobID string) ([]byte, error) {
	return pollAsyncJSON(ctx, c.HTTPClient, c.BaseURL+"/v1/videos/dubbing/"+jobID, c.BearerToken, c.PollInterval)
}

func (c *HTTPMediaClient) getBytes(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s failed (%d): %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// HTTPLipSyncClient talks to a deployed video-lipsync-tbdub Modal worker using Bearer auth.
type HTTPLipSyncClient struct {
	BaseURL      string
	BearerToken  string
	PollInterval time.Duration
	HTTPClient   *http.Client
}

func NewHTTPLipSyncClient(baseURL, bearerToken string, client *http.Client) *HTTPLipSyncClient {
	if client == nil {
		client = &http.Client{Timeout: 180 * time.Second}
	}
	return &HTTPLipSyncClient{
		BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		BearerToken:  strings.TrimSpace(bearerToken),
		PollInterval: 3 * time.Second,
		HTTPClient:   client,
	}
}

func (c *HTTPLipSyncClient) UploadInput(ctx context.Context, filename, contentType string, data []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/inputs", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	req.Header.Set("Content-Type", contentType)
	if filename != "" {
		req.Header.Set("X-Filename", filename)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("POST /v1/inputs failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.URI == "" {
		return "", fmt.Errorf("invalid /v1/inputs response: %s", string(body))
	}
	return out.URI, nil
}

func (c *HTTPLipSyncClient) LipSync(ctx context.Context, req LipSyncRequest) (LipSyncResult, error) {
	rawReq, err := json.Marshal(req)
	if err != nil {
		return LipSyncResult{}, err
	}
	var payload map[string]any
	if err := json.Unmarshal(rawReq, &payload); err != nil {
		return LipSyncResult{}, err
	}
	payload["action"] = "lipsync"
	raw, err := json.Marshal(payload)
	if err != nil {
		return LipSyncResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/videos/dubbing", bytes.NewReader(raw))
	if err != nil {
		return LipSyncResult{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.BearerToken)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return LipSyncResult{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return LipSyncResult{}, err
	}
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return LipSyncResult{}, fmt.Errorf("POST /v1/videos/dubbing (lipsync) failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var sub struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &sub); err != nil || sub.ID == "" {
		return LipSyncResult{}, fmt.Errorf("missing job id in lipsync submit response: %s", string(body))
	}
	rawDone, err := pollAsyncJSON(ctx, c.HTTPClient, c.BaseURL+"/v1/videos/dubbing/"+sub.ID, c.BearerToken, c.PollInterval)
	if err != nil {
		return LipSyncResult{}, err
	}
	var parsed struct {
		DurationMS     int    `json:"duration_ms"`
		VideoURL       string `json:"video_url"`
		OutputVideoURI string `json:"output_video_uri"`
		Metadata       struct {
			DurationMS        int     `json:"duration_ms"`
			InferenceMode     string  `json:"inference_mode"`
			NumSteps          int     `json:"num_steps"`
			GatedInCount      int     `json:"gated_in_count"`
			PassthroughCount  int     `json:"passthrough_count"`
			GPUFramesSavedPct float64 `json:"gpu_frames_saved_pct"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rawDone, &parsed); err != nil {
		return LipSyncResult{}, fmt.Errorf("decode lipsync result: %w", err)
	}
	durMS := parsed.DurationMS
	if durMS == 0 {
		durMS = parsed.Metadata.DurationMS
	}
	contentPath := parsed.VideoURL
	if contentPath == "" {
		contentPath = "/v1/videos/dubbing/" + sub.ID + "/content"
	}
	return LipSyncResult{
		LipSyncJobID:      sub.ID,
		DurationMS:        durMS,
		InferenceMode:     parsed.Metadata.InferenceMode,
		NumSteps:          parsed.Metadata.NumSteps,
		GatedInCount:      parsed.Metadata.GatedInCount,
		PassthroughCount:  parsed.Metadata.PassthroughCount,
		GPUFramesSavedPct: parsed.Metadata.GPUFramesSavedPct,
		ContentPath:       contentPath,
		OutputVideoURI:    parsed.OutputVideoURI,
	}, nil
}

func (c *HTTPLipSyncClient) FetchOutputVideo(ctx context.Context, jobID string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/videos/dubbing/"+jobID+"/content", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /v1/videos/dubbing/%s/content failed (%d): %s", jobID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// HTTPSpeechClient talks to a deployed tts-indextts25 or tts-voxcpm2 Modal worker.
type HTTPSpeechClient struct {
	BaseURL      string
	BearerToken  string
	PollInterval time.Duration
	HTTPClient   *http.Client
}

func NewHTTPSpeechClient(baseURL, bearerToken string, client *http.Client) *HTTPSpeechClient {
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &HTTPSpeechClient{
		BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		BearerToken:  strings.TrimSpace(bearerToken),
		PollInterval: 1500 * time.Millisecond,
		HTTPClient:   client,
	}
}

func (c *HTTPSpeechClient) Synthesize(ctx context.Context, req SpeechSynthRequest) (SpeechSynthResult, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/audio/speech", bytes.NewReader(raw))
	if err != nil {
		return SpeechSynthResult{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.BearerToken)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return SpeechSynthResult{}, err
	}
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return SpeechSynthResult{}, fmt.Errorf("POST /v1/audio/speech failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var sub struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &sub); err != nil || sub.ID == "" {
		return SpeechSynthResult{}, fmt.Errorf("missing job id in speech submit response: %s", string(body))
	}

	rawDone, err := pollAsyncJSON(ctx, c.HTTPClient, c.BaseURL+"/v1/audio/speech/"+sub.ID, c.BearerToken, c.PollInterval)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	var done struct {
		DurationMS int `json:"duration_ms"`
		Metadata   struct {
			DurationMS         int     `json:"duration_ms"`
			DurationFactorUsed float64 `json:"duration_factor_used"`
			SlotLocked         bool    `json:"slot_locked"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rawDone, &done); err != nil {
		return SpeechSynthResult{}, fmt.Errorf("decode speech status: %w", err)
	}
	durMS := done.DurationMS
	if durMS == 0 {
		durMS = done.Metadata.DurationMS
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/audio/speech/"+sub.ID+"/content", nil)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	dlReq.Header.Set("Authorization", "Bearer "+c.BearerToken)
	dlResp, err := c.HTTPClient.Do(dlReq)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	defer dlResp.Body.Close()
	audioBytes, err := io.ReadAll(io.LimitReader(dlResp.Body, 32<<20))
	if err != nil {
		return SpeechSynthResult{}, err
	}
	if dlResp.StatusCode != http.StatusOK || len(audioBytes) == 0 {
		return SpeechSynthResult{}, fmt.Errorf("GET /v1/audio/speech/%s/content failed (%d)", sub.ID, dlResp.StatusCode)
	}
	return SpeechSynthResult{
		JobID:              sub.ID,
		AudioBytes:         audioBytes,
		DurationMS:         durMS,
		DurationFactorUsed: done.Metadata.DurationFactorUsed,
		SlotLocked:         done.Metadata.SlotLocked,
	}, nil
}

func pollAsyncJSON(ctx context.Context, client *http.Client, url, bearer string, interval time.Duration) ([]byte, error) {
	if interval <= 0 {
		interval = time.Second
	}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			// Transient error: sleep and retry
		} else if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("poll %s failed (%d): %s", url, resp.StatusCode, strings.TrimSpace(string(body)))
		} else {
			var probe struct {
				Status string `json:"status"`
				Error  *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(body, &probe); err != nil {
				return nil, fmt.Errorf("decode poll JSON: %w", err)
			}
			switch probe.Status {
			case "completed":
				return body, nil
			case "failed", "cancelled":
				msg := probe.Status
				if probe.Error != nil && probe.Error.Message != "" {
					msg = fmt.Sprintf("%s (%s)", probe.Error.Message, probe.Error.Code)
				}
				return nil, fmt.Errorf("remote job %s: %s", probe.Status, msg)
			}
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
