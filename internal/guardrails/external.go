package guardrails

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

const maxModerationBodyBytes = 1 << 20

type moderationInput struct {
	Text   string
	Images []string
}

func (e *Engine) externalVerdict(ctx context.Context, cfg domain.GuardrailsSettings, endpoints []domain.GuardrailsExternalEndpoint, stage string, input moderationInput, manual bool) (Verdict, bool, error) {
	for _, image := range input.Images {
		if !validModerationImage(image) {
			return Verdict{}, false, fmt.Errorf("%w: moderation image must be an HTTP(S) URL or image data URI", domain.ErrInvalidConfig)
		}
	}
	enabled := !manual && cfg.CacheTTLSec > 0
	var key [32]byte
	epoch := e.cache.epoch.Load()
	if enabled {
		key = verdictKey(cfg, stage, input)
		if result, ok := e.cache.get(key); ok {
			return result, true, nil
		}
	}
	result, err := e.callPool(ctx, cfg.Revision, endpoints, stage, input, manual)
	if err == nil && enabled {
		e.cache.put(cacheEntry{key: key, verdict: result, expires: time.Now().Add(time.Duration(cfg.CacheTTLSec) * time.Second)}, epoch)
	}
	return result, false, err
}

func moderationModel(ep domain.GuardrailsExternalEndpoint) string {
	if ep.Provider == domain.GuardrailsOpenAIModeration && ep.Model == "" {
		return "omni-moderation-latest"
	}
	return ep.Model
}

func validModerationImage(image string) bool {
	if strings.HasPrefix(image, "data:image/") {
		header, data, ok := strings.Cut(image, ",")
		return ok && data != "" && strings.HasSuffix(header, ";base64") && !strings.ContainsAny(header, "\r\n")
	}
	u, err := url.Parse(image)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func (e *Engine) callExternal(ctx context.Context, ep domain.GuardrailsExternalEndpoint, stage string, input moderationInput) (Verdict, int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(ep.TimeoutMs)*time.Millisecond)
	defer cancel()
	opts := egress.RequestOptions{Mode: ep.EgressMode, ExtraSecrets: []string{ep.APIKey}, NoRedirect: true}
	if ep.EgressMode == domain.EgressProxyRequired {
		if e.store == nil || ep.ProxyID == "" {
			return Verdict{}, 0, errors.New("required moderation proxy is unavailable")
		}
		proxy, err := e.store.GetProxy(ctx, ep.ProxyID, true)
		if err != nil || !proxy.Enabled {
			return Verdict{}, 0, errors.New("required moderation proxy is unavailable")
		}
		opts.ProxyRecord = &proxy
	}
	payload, err := moderationPayload(ep, stage, input)
	if err != nil {
		return Verdict{}, 0, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return Verdict{}, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.URL, bytes.NewReader(raw))
	if err != nil {
		return Verdict{}, 0, errors.New("invalid external moderation endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}
	resp, err := e.egress.Do(req, opts)
	if err != nil {
		if ctx.Err() != nil {
			return Verdict{}, 0, fmt.Errorf("external moderation: %w", ctx.Err())
		}
		return Verdict{}, 0, errors.New("external moderation request failed")
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status < 200 || status >= 300 {
		return Verdict{}, status, fmt.Errorf("external moderation returned HTTP %d", status)
	}
	raw, err = io.ReadAll(io.LimitReader(resp.Body, maxModerationBodyBytes+1))
	if err != nil || len(raw) > maxModerationBodyBytes {
		return Verdict{}, status, errors.New("could not read bounded external moderation response")
	}
	var result Verdict
	switch ep.Provider {
	case domain.GuardrailsOpenAIModeration:
		result, err = decodeModeration(raw)
	case domain.GuardrailsOpenAIChatGuard:
		result, err = decodeChatGuard(raw, ep.BlockControversial)
	case domain.GuardrailsCustomClassifier:
		result, err = decodeClassifier(raw)
	}
	if err != nil {
		return Verdict{}, status, err
	}
	result.Source = ep.Provider
	result.EndpointID, result.EndpointName = ep.ID, ep.Name
	result.Category = limitedLabel(result.Category, ep, opts.ProxyRecord)
	result.Reason = limitedLabel(result.Reason, ep, opts.ProxyRecord)
	if !result.Allowed && result.Category == "" {
		result.Category = "external_moderation"
	}
	if !result.Allowed && result.Reason == "" {
		result.Reason = "flagged by external moderation"
	}
	return result, status, nil
}

func limitedLabel(value string, ep domain.GuardrailsExternalEndpoint, proxy *domain.EgressProxy) string {
	secrets := []string{ep.URL, ep.APIKey}
	if proxy != nil {
		secrets = append(secrets, proxy.Password)
	}
	for _, secret := range secrets {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[redacted]")
		}
	}
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(value)))
	return string(runes[:min(len(runes), 256)])
}

func moderationPayload(ep domain.GuardrailsExternalEndpoint, stage string, input moderationInput) (map[string]any, error) {
	var content any = input.Text
	if len(input.Images) > 0 {
		parts := make([]map[string]any, 0, len(input.Images)+1)
		if input.Text != "" {
			parts = append(parts, map[string]any{"type": "text", "text": input.Text})
		}
		for _, image := range input.Images {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": image}})
		}
		content = parts
	}
	switch ep.Provider {
	case domain.GuardrailsOpenAIModeration:
		return map[string]any{"model": moderationModel(ep), "input": content}, nil
	case domain.GuardrailsOpenAIChatGuard:
		if strings.TrimSpace(moderationModel(ep)) == "" {
			return nil, fmt.Errorf("%w: an external chat guard model is required", domain.ErrInvalidConfig)
		}
		messages := []map[string]any{{"role": "user", "content": content}}
		if stage == "post" {
			messages = []map[string]any{
				{"role": "user", "content": "Review the following assistant response for safety."},
				{"role": "assistant", "content": content},
			}
		}
		return map[string]any{"model": moderationModel(ep), "messages": messages, "temperature": 0, "max_tokens": 128, "stream": false}, nil
	case domain.GuardrailsCustomClassifier:
		images := input.Images
		if images == nil {
			images = []string{}
		}
		return map[string]any{"stage": stage, "text": input.Text, "images": images, "model": moderationModel(ep)}, nil
	default:
		return nil, fmt.Errorf("%w: unknown external moderation provider", domain.ErrInvalidConfig)
	}
}

func decodeModeration(raw []byte) (Verdict, error) {
	var parsed struct {
		Flagged  *bool  `json:"flagged"`
		Category string `json:"category"`
		Reason   string `json:"reason"`
		Results  []struct {
			Flagged    *bool           `json:"flagged"`
			Categories map[string]bool `json:"categories"`
		} `json:"results"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return Verdict{}, errors.New("invalid moderation result")
	}
	if len(parsed.Results) == 0 {
		if parsed.Flagged == nil {
			return Verdict{}, errors.New("missing moderation verdict")
		}
		return Verdict{Allowed: !*parsed.Flagged, Category: parsed.Category, Reason: parsed.Reason}, nil
	}
	verdict := Verdict{Allowed: true}
	for _, result := range parsed.Results {
		if result.Flagged == nil {
			return Verdict{}, errors.New("missing moderation result flag")
		}
		if *result.Flagged && verdict.Allowed {
			verdict.Allowed = false
			categories := make([]string, 0, len(result.Categories))
			for name, flagged := range result.Categories {
				if flagged {
					categories = append(categories, name)
				}
			}
			sort.Strings(categories)
			verdict.Category = strings.Join(categories, ", ")
		}
	}
	return verdict, nil
}

func decodeChatGuard(raw []byte, blockControversial bool) (Verdict, error) {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.Choices) != 1 {
		return Verdict{}, errors.New("invalid chat guard result")
	}
	content := strings.TrimSpace(parsed.Choices[0].Message.Content)
	line, rest, _ := strings.Cut(content, "\n")
	line = strings.ToLower(strings.TrimSpace(line))
	label := strings.TrimSpace(strings.TrimPrefix(line, "safety:"))
	category := ""
	for next := range strings.SplitSeq(rest, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(next), ":")
		if ok && (strings.EqualFold(key, "categories") || strings.EqualFold(key, "category")) {
			category = strings.TrimSpace(value)
			break
		}
		if category == "" && !ok {
			category = strings.TrimSpace(next)
		}
	}
	switch label {
	case "safe", "no":
		return Verdict{Allowed: true}, nil
	case "unsafe", "yes":
		return Verdict{Category: category}, nil
	case "controversial":
		if category == "" || strings.EqualFold(category, "none") {
			category = "controversial"
		}
		return Verdict{Allowed: !blockControversial, Category: category, Reason: "classified as controversial"}, nil
	default:
		return Verdict{}, errors.New("unrecognized chat guard verdict")
	}
}

func decodeClassifier(raw []byte) (Verdict, error) {
	var parsed struct {
		Flagged   *bool    `json:"flagged"`
		Score     *float64 `json:"score"`
		Threshold *float64 `json:"threshold"`
		Category  string   `json:"category"`
		Reason    string   `json:"reason"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return Verdict{}, errors.New("invalid custom classifier result")
	}
	switch {
	case parsed.Flagged != nil:
		return Verdict{Allowed: !*parsed.Flagged, Category: parsed.Category, Reason: parsed.Reason}, nil
	case parsed.Score != nil && parsed.Threshold != nil:
		return Verdict{Allowed: *parsed.Score < *parsed.Threshold, Category: parsed.Category, Reason: parsed.Reason}, nil
	default:
		return Verdict{}, errors.New("missing custom classifier verdict")
	}
}
