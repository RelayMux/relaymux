package multimodal

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
)

var webhookBackoff = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	45 * time.Second,
	2 * time.Minute,
	5 * time.Minute,
}

// DeliverWebhooksOnce dispatches due Outbox customer webhooks strictly via internal/egress (SSRF guarded).
func (s *Service) DeliverWebhooksOnce(ctx context.Context) error {
	now := s.nowFn()
	items, err := s.store.ListDueWebhookDeliveries(ctx, now, 25)
	if err != nil {
		return err
	}
	for _, item := range items {
		task, err := s.store.GetAsyncTask(ctx, item.TaskID, true)
		if err != nil {
			continue
		}
		ts := strconv.FormatInt(now.Unix(), 10)
		sig := SignWebhookPayload(task.WebhookSecret, ts, item.PayloadJSON)

		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		httpReq, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, item.URL, bytes.NewBufferString(item.PayloadJSON))
		if reqErr != nil {
			cancel()
			_ = s.store.MarkWebhookRetryOrFailed(ctx, item.EventID, 0, reqErr.Error(), nextRetryTime(now, item.Attempts), len(webhookBackoff))
			continue
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("X-RelayMux-Event-Id", item.EventID)
		httpReq.Header.Set("X-RelayMux-Timestamp", ts)
		if sig != "" {
			httpReq.Header.Set("X-RelayMux-Signature", sig)
		}

		resp, doErr := s.egress.Do(httpReq, egress.RequestOptions{
			Mode:         domain.EgressDirect,
			ExtraSecrets: []string{task.WebhookSecret},
		})
		cancel()
		if doErr != nil {
			// SSRF / egress blocks are terminal or retried safely without leaking secrets.
			maxAttempts := len(webhookBackoff)
			if egress.IsBlocked(doErr) {
				maxAttempts = 1
			}
			_ = s.store.MarkWebhookRetryOrFailed(ctx, item.EventID, 0, doErr.Error(), nextRetryTime(now, item.Attempts), maxAttempts)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			_ = s.store.MarkWebhookDelivered(ctx, item.EventID, resp.StatusCode)
		} else {
			_ = s.store.MarkWebhookRetryOrFailed(ctx, item.EventID, resp.StatusCode, fmt.Sprintf("http %d", resp.StatusCode), nextRetryTime(now, item.Attempts), len(webhookBackoff))
		}
	}
	return nil
}

// SignWebhookPayload formats `v1=<hex(HMAC-SHA256(secret, ts + "." + rawBody))>`.
func SignWebhookPayload(secret, timestamp, rawBody string) string {
	if strings.TrimSpace(secret) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write([]byte(rawBody))
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

func buildWebhookPayload(t domain.AsyncTask) string {
	if strings.TrimSpace(t.WebhookURL) == "" {
		return ""
	}
	b, err := json.Marshal(map[string]any{
		"event": "task." + string(t.Status),
		"task":  SanitizeTask(t),
	})
	if err != nil {
		return ""
	}
	return string(b)
}

func nextRetryTime(now time.Time, attempts int) time.Time {
	idx := attempts
	if idx < 0 {
		idx = 0
	}
	if idx >= len(webhookBackoff) {
		idx = len(webhookBackoff) - 1
	}
	return now.Add(webhookBackoff[idx])
}

func normalizedToQuantities(u pluginrt.NormalizedUsage, modality domain.Modality) pricing.Quantities {
	q := pricing.Quantities{pricing.Calls: 1}
	if v := u["calls"]; v > 0 {
		q[pricing.Calls] = v
	}
	if v := u["images"]; v > 0 {
		q[pricing.Images] = v
	}
	if v := u["characters"]; v > 0 {
		q[pricing.Characters] = v
	}
	input, hasInput := u["input_tokens"]
	output, hasOutput := u["output_tokens"]
	if hasInput || hasOutput {
		// Multimodal adapters report plain token counts. Per-token retail books
		// also require explicit quantities for the two cache meters.
		q[pricing.Input] = input
		q[pricing.Output] = output
		q[pricing.Cached] = 0
		q[pricing.Written] = 0
	}
	if modality == domain.ModalityAudio {
		for _, key := range []string{"audio_ms", "final_duration_ms", "duration_ms"} {
			if v, exists := u[key]; exists {
				q[pricing.AudioMS] = v
				break
			}
		}
	}
	if v := u["output_video_ms"]; v > 0 {
		q[pricing.OutputMS] = v
	}
	if v := u["input_video_ms"]; v > 0 {
		q[pricing.InputMS] = v
	}
	if secs := u["seconds"]; secs > 0 {
		ms := secs * 1000
		if modality == domain.ModalityAudio {
			if _, measured := q[pricing.AudioMS]; !measured {
				q[pricing.AudioMS] = ms
			}
		} else {
			if q[pricing.OutputMS] == 0 {
				q[pricing.OutputMS] = ms
			}
		}
	}
	return q
}
