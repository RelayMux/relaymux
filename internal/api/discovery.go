package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) storefrontModels(ctx context.Context) ([]publicModelView, domain.Currency) {
	if s.fullStore == nil {
		return nil, domain.USD
	}
	cfg, _ := s.fullStore.CommerceSettings(ctx)
	cur := cfg.BaseCurrency
	if !cur.Valid() {
		cur = domain.USD
	}
	models, err := s.fullStore.ListModels(ctx, true)
	if err != nil {
		return nil, cur
	}
	out := make([]publicModelView, 0, len(models))
	for _, m := range models {
		if !m.VisibleInStorefront {
			continue
		}
		out = append(out, publicModelView{
			ID:                   m.ID,
			DisplayName:          m.DisplayName,
			Modality:             m.Modality,
			AccessMode:           m.AccessMode,
			BillingMode:          m.BillingMode,
			InputMicroPer1M:      m.InputMicroPer1M,
			OutputMicroPer1M:     m.OutputMicroPer1M,
			CacheReadMicroPer1M:  m.CacheReadMicroPer1M,
			CacheWriteMicroPer1M: m.CacheWriteMicroPer1M,
			FixedMicro:           m.FixedMicro,
			RetailSpecJSON:       m.RetailSpecJSON,
			Capabilities:         domain.PublicModelCapabilities(m.CapabilitiesJSON),
		})
	}
	return out, cur
}

type storefrontPlansView struct {
	Currency     domain.Currency           `json:"currency"`
	PlansEnabled bool                      `json:"plans_enabled"`
	Plans        []domain.SubscriptionPlan `json:"data"`
}

func (s *Server) storefrontPlans(ctx context.Context) (storefrontPlansView, error) {
	out := storefrontPlansView{Currency: domain.USD, Plans: []domain.SubscriptionPlan{}}
	if s.subscription == nil || s.fullStore == nil {
		return out, nil
	}
	enabled, err := s.portalPlansEnabled(ctx)
	if err != nil {
		return out, err
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		return out, err
	}
	if cfg.BaseCurrency.Valid() {
		out.Currency = cfg.BaseCurrency
	}
	out.PlansEnabled = enabled
	if !enabled {
		return out, nil
	}
	plans, err := s.subscription.ListPublicPlans(ctx)
	if err != nil {
		return out, err
	}
	out.Plans = append(out.Plans, plans...)
	return out, nil
}

func formatMicroPrice(micro int64, cur domain.Currency) string {
	symbol := "$"
	if cur == domain.CNY {
		symbol = "CNY "
	}
	return fmt.Sprintf("%s%.4f", symbol, float64(micro)/float64(domain.MicroScale))
}

func (s *Server) handleLLMsTxt(w http.ResponseWriter, r *http.Request) {
	cfg := s.resolveBrandForRequest(r)
	baseURL := effectiveAPIBaseURL(cfg, r)
	models, cur := s.storefrontModels(r.Context())
	plans, _ := s.storefrontPlans(r.Context())

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n> %s\n\n", cfg.BrandName, cfg.Description)
	fmt.Fprintf(&b, "## Endpoints\n")
	fmt.Fprintf(&b, "- Base URL: %s\n", baseURL)
	fmt.Fprintf(&b, "- OpenAPI 3.1: /openapi.json\n")
	fmt.Fprintf(&b, "- Read-Only MCP (JSON-RPC 2.0): /mcp\n")
	fmt.Fprintf(&b, "- Health Probe: /health\n")
	fmt.Fprintf(&b, "- Docs Portal: /docs\n\n")

	fmt.Fprintf(&b, "## Authentication\n")
	fmt.Fprintf(&b, "Pass your virtual API key via `Authorization: Bearer sk-rm-...`, `x-api-key`, `x-goog-api-key`, or `?key=`.\n\n")

	fmt.Fprintf(&b, "## API Operations\n")
	fmt.Fprintf(&b, "- `POST /v1/chat/completions` — Chat completions (streaming & non-streaming)\n")
	fmt.Fprintf(&b, "- `POST /v1/responses` — Structured responses API\n")
	fmt.Fprintf(&b, "- `POST /v1/messages` — Messages API\n")
	fmt.Fprintf(&b, "- `POST /v1beta/models/{model}:generateContent` — Generative content & streaming\n")
	fmt.Fprintf(&b, "- `POST /v1/images/generations` — Image generation (sync or async)\n")
	fmt.Fprintf(&b, "- `POST /v1/videos` — Async video generation (`202 Accepted`)\n")
	fmt.Fprintf(&b, "- `POST /v1/audio/speech` & `POST /v1/audio/transcriptions` — Speech synthesis (sync or async `202`) & transcription\n")
	for _, entry := range discoveryOperations {
		fmt.Fprintf(&b, "- `%s %s` - %s\n", strings.ToUpper(entry.Method), entry.Path, entry.Description)
	}
	fmt.Fprintf(&b, "  - `POST /v1/audio/speech` JSON body: `{\"model\":\"<id>\",\"input\":\"...\",\"voice\":\"alloy\",\"response_format\":\"mp3\"}` (managed TTS models return `202 Accepted` and accept open tuning parameters including `instructions`, `reference_audio`, `emo_audio`, `emo_vector`, `duration_factor`, `target_duration_ms`, `speed`, `pause_ms`, `target_lufs`, `seed`; poll `GET /v1/tasks/{id}`).\n")
	fmt.Fprintf(&b, "  - `POST /v1/videos/dubbing` JSON body: `{\"model\":\"<id>\",\"action\":\"prep|mix|lipsync\",...}` (async `202 Accepted`; supports stem separation + diarization `prep`, pure-CPU lossless `-c:v copy` sidechain `mix`, and shot-gated visual `lipsync` with `inference_mode: \"student\"|\"teacher\"`, `num_steps`, `face_gate_enabled`, `audio_preserve_mix`; poll `GET /v1/tasks/{id}`).\n")
	fmt.Fprintf(&b, "  - `POST /v1/audio/generations` JSON body: `{\"model\":\"<id>\",\"content\":[{\"type\":\"text\",\"text\":\"...\"}],\"output_format\":\"mp3\"}` (`content` must be a non-empty array; `output_format` recommends `mp3` and supports `mp3`, `wav`, `pcm`, `ogg_opus`; poll `GET /v1/tasks/{id}`).\n")
	fmt.Fprintf(&b, "  - `POST /v1/audio/music` JSON body: `{\"model\":\"<id>\",\"prompt\":\"...\",\"instrumental\":true,\"duration\":60,\"audio_format\":\"mp3\"}` (`instrumental` is canonical and `is_instrumental` is accepted as a compatible alias; `duration` accepts `duration_seconds`/`seconds`; `audio_format` supports `mp3`, `wav`, `flac`; poll `GET /v1/audio/music/{id}`).\n")
	fmt.Fprintf(&b, "- `GET /v1/tasks`, `GET /v1/tasks/{id}`, `POST /v1/tasks/{id}/cancel` — Async job lifecycle\n")
	fmt.Fprintf(&b, "- `GET /v1/entitlements` — Active and scheduled subscription entitlements, key budget, and wallet summary\n")
	fmt.Fprintf(&b, "- `GET /v2/usage?request_id=<id>` — Account balance and a single usage record\n")
	fmt.Fprintf(&b, "- `GET /v2/usage/{request_id}` — Single usage record with its original ledger currency and exact micro amounts\n")
	fmt.Fprintf(&b, "- `GET /v1/media/{id}?exp=&sig=` — Short-lived signed media download\n\n")

	fmt.Fprintf(&b, "## Live Model Catalog (%d available)\n", len(models))
	if len(models) == 0 {
		fmt.Fprintf(&b, "- No public models published yet.\n")
	} else {
		for _, m := range models {
			switch m.BillingMode {
			case domain.BillingPerCall:
				fmt.Fprintf(&b, "- `%s` (%s · %s): %s / call\n", m.ID, m.DisplayName, m.Modality, formatMicroPrice(m.FixedMicro, cur))
			case domain.BillingItems:
				fmt.Fprintf(&b, "- `%s` (%s · %s): metered by modality units\n", m.ID, m.DisplayName, m.Modality)
			default:
				fmt.Fprintf(&b, "- `%s` (%s · %s): in %s / 1M, out %s / 1M\n",
					m.ID, m.DisplayName, m.Modality,
					formatMicroPrice(m.InputMicroPer1M, cur),
					formatMicroPrice(m.OutputMicroPer1M, cur),
				)
			}
		}
	}

	if len(plans.Plans) > 0 {
		fmt.Fprintf(&b, "\n## Subscription Plans\n")
		for _, p := range plans.Plans {
			fmt.Fprintf(&b, "- **%s** (`%s`): %s / %d days (%s · %s)\n", p.Name, p.ID, formatMicroPrice(p.PriceMicro, cur), p.DurationDays, p.NormalizedQuotaUnit(), p.NormalizedStackingMode())
		}
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	cfg := s.resolveBrandForRequest(r)
	baseURL := effectiveAPIBaseURL(cfg, r)
	models, _ := s.storefrontModels(r.Context())

	modelIDs := make([]string, 0, len(models))
	for _, m := range models {
		modelIDs = append(modelIDs, m.ID)
	}

	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       cfg.BrandName + " Gateway API",
			"version":     s.version,
			"description": cfg.Description,
		},
		"servers": []map[string]any{{"url": baseURL}},
		"paths": map[string]any{
			"/health":                         map[string]any{"get": map[string]any{"summary": "Gateway readiness probe"}},
			"/api/v1/brand":                   map[string]any{"get": map[string]any{"summary": "Resolve active tenant brand metadata"}},
			"/v1/models":                      map[string]any{"get": map[string]any{"summary": "List permitted models"}},
			"/v1/usage":                       map[string]any{"get": map[string]any{"summary": "Account balance and usage history"}},
			"/v1/entitlements":                map[string]any{"get": map[string]any{"summary": "Active and scheduled subscription entitlements and key quota summary"}},
			"/v1/chat/completions":            map[string]any{"post": map[string]any{"summary": "Chat completions (streaming & non-streaming)"}},
			"/v1/responses":                   map[string]any{"post": map[string]any{"summary": "Responses API"}},
			"/v1/messages":                    map[string]any{"post": map[string]any{"summary": "Messages API"}},
			"/v1beta/models/{model}:{action}": map[string]any{"post": map[string]any{"summary": "Generative content and stream API"}},
			"/v1/images/generations":          map[string]any{"post": map[string]any{"summary": "Generate images (sync or async)"}},
			"/v1/videos":                      map[string]any{"post": map[string]any{"summary": "Submit async video generation job (202 Accepted)"}},
			"/v1/audio/speech":                map[string]any{"post": map[string]any{"summary": "Synthesize speech audio"}},
			"/v1/audio/transcriptions":        map[string]any{"post": map[string]any{"summary": "Transcribe audio to text"}},
			"/v1/tasks":                       map[string]any{"get": map[string]any{"summary": "List async tasks for current account"}},
			"/v1/tasks/{id}":                  map[string]any{"get": map[string]any{"summary": "Inspect async task state and white-label result"}},
			"/v1/tasks/{id}/cancel":           map[string]any{"post": map[string]any{"summary": "Cancel active async task and release balance hold"}},
			"/v1/media/{id}":                  map[string]any{"get": map[string]any{"summary": "Stream short-lived signed media asset"}},
			"/mcp":                            map[string]any{"post": map[string]any{"summary": "Read-only MCP JSON-RPC 2.0 catalog discovery"}},
		},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{"type": "http", "scheme": "bearer"},
			},
			"schemas": map[string]any{
				"ModelID": map[string]any{
					"type": "string",
					"enum": modelIDs,
				},
			},
		},
	}
	paths := spec["paths"].(map[string]any)
	addUsageV2OpenAPI(paths, spec["components"].(map[string]any)["schemas"].(map[string]any))
	for _, entry := range discoveryOperations {
		methods, _ := paths[entry.Path].(map[string]any)
		if methods == nil {
			methods = map[string]any{}
			paths[entry.Path] = methods
		}
		methods[entry.Method] = map[string]any{"summary": entry.Description}
	}
	addAudioSpeechOpenAPI(paths, spec["components"].(map[string]any)["schemas"].(map[string]any))
	addAudioGenerationsOpenAPI(paths, spec["components"].(map[string]any)["schemas"].(map[string]any))
	addAudioMusicOpenAPI(paths, spec["components"].(map[string]any)["schemas"].(map[string]any))
	addVideoDubbingOpenAPI(paths, spec["components"].(map[string]any)["schemas"].(map[string]any))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, spec)
}

func addUsageV2OpenAPI(paths, schemas map[string]any) {
	decimal := map[string]any{"type": "string", "pattern": "^-?[0-9]+$"}
	text := map[string]any{"type": "string"}
	count := map[string]any{"type": "integer", "format": "int64", "minimum": 0}
	money := map[string]any{"$ref": "#/components/schemas/UsageMoney"}
	item := map[string]any{"$ref": "#/components/schemas/UsageRecordV2"}
	schemas["UsageMoney"] = map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"micro", "currency"},
		"properties": map[string]any{"micro": decimal, "currency": map[string]any{"type": "string", "enum": []string{"CNY", "USD"}}},
	}
	schemas["UsageRecordV2"] = map[string]any{
		"type": "object", "additionalProperties": false,
		"description": "Usage settlement in the ledger currency of the recorded generation.",
		"required": []string{
			"generation", "request_id", "model", "created_at", "input_tokens", "output_tokens", "cached_input_tokens",
			"cache_write_tokens", "reasoning_tokens", "charge", "wallet_debit", "debt", "allowance",
			"funding_source", "status_code", "error_code",
		},
		"properties": map[string]any{
			"generation": decimal, "request_id": text, "model": text,
			"created_at":   map[string]any{"type": "string", "format": "date-time"},
			"input_tokens": count, "output_tokens": count, "cached_input_tokens": count,
			"cache_write_tokens": count, "reasoning_tokens": count,
			"charge": money, "wallet_debit": money, "debt": money, "allowance": money,
			"funding_source": text, "status_code": map[string]any{"type": "integer"}, "error_code": text,
		},
	}
	schemas["UsageHistoryV2"] = map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"generation", "balance", "held", "debt", "records"},
		"properties": map[string]any{
			"generation": decimal, "balance": money, "held": money, "debt": money,
			"records": map[string]any{"type": "array", "items": item},
		},
	}
	operation := func(summary, response, schema string, parameters []map[string]any) map[string]any {
		return map[string]any{"get": map[string]any{
			"summary": summary, "security": []map[string][]string{{"bearerAuth": {}}}, "parameters": parameters,
			"responses": map[string]any{
				"200": map[string]any{"description": response, "content": map[string]any{
					"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/" + schema}},
				}},
				"400": map[string]any{"description": "Invalid request parameters."},
				"401": map[string]any{"description": "Missing or invalid API key."},
				"404": map[string]any{"description": "No usage record with that request ID is visible to the authenticated account."},
				"409": map[string]any{"description": "The ledger currency could not be read consistently."},
			},
		}}
	}
	idSchema := map[string]any{"type": "string", "minLength": 1}
	paths["/v2/usage"] = operation("Account balance and usage history",
		"Balance in the current ledger currency and usage records. With request_id, records contains exactly one item.", "UsageHistoryV2",
		[]map[string]any{
			{"name": "limit", "in": "query", "description": "Maximum number of records in unfiltered history.",
				"schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 50}},
			{"name": "request_id", "in": "query", "description": "Exact request ID for one record in the authenticated account.", "schema": idSchema},
		})
	paths["/v2/usage/{request_id}"] = operation("Look up a single usage settlement",
		"One usage record with amounts in its original ledger currency.", "UsageRecordV2",
		[]map[string]any{{"name": "request_id", "in": "path", "required": true, "schema": idSchema}})
}

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	var req mcpRequest
	if err := decodeJSONBody(r, &req); err != nil || req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32600, "message": "invalid JSON-RPC 2.0 request"},
		})
		return
	}

	writeMCPResult := func(result any) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
	}
	writeMCPError := func(code int, msg string) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": code, "message": msg},
		})
	}

	cfg := s.resolveBrandForRequest(r)

	switch req.Method {
	case "initialize":
		writeMCPResult(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name":    cfg.BrandName,
				"version": s.version,
			},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusNoContent)
	case "ping":
		writeMCPResult(map[string]any{})
	case "tools/list":
		enabled, err := s.portalPlansEnabled(r.Context())
		if err != nil {
			writeMCPError(-32603, "could not read plan availability")
			return
		}
		tools := []map[string]any{
			{
				"name":        "list_models",
				"description": "List published catalog models and pricing metadata (read-only).",
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"modality": map[string]any{"type": "string", "description": "Optional modality filter: llm, image, video, audio"},
					},
				},
			},
			{
				"name":        "get_model_spec",
				"description": "Fetch full public specification for a published model ID (read-only).",
				"inputSchema": map[string]any{
					"type":     "object",
					"required": []string{"model_id"},
					"properties": map[string]any{
						"model_id": map[string]any{"type": "string"},
					},
				},
			},
			{
				"name":        "list_api_operations",
				"description": "Discover API endpoints including /v1/rerank, /v1/images/edits and /v1/audio/translations.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			},
		}
		if enabled {
			tools = append(tools, map[string]any{
				"name":        "list_plans",
				"description": "List active public subscription plans and rolling allowances (read-only).",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			})
		}
		writeMCPResult(map[string]any{"tools": tools})
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeMCPError(-32602, "invalid tool call parameters")
			return
		}
		s.handleMCPToolCall(r, params.Name, params.Arguments, writeMCPResult, writeMCPError)
	default:
		writeMCPError(-32601, "method not found")
	}
}

func (s *Server) handleMCPToolCall(
	r *http.Request,
	name string,
	args map[string]any,
	writeResult func(any),
	writeError func(int, string),
) {
	wrapPayload := func(data any) {
		raw, _ := json.Marshal(data)
		writeResult(map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(raw)}},
			"structuredContent": data,
		})
	}

	switch name {
	case "list_models":
		models, cur := s.storefrontModels(r.Context())
		modFilter, _ := args["modality"].(string)
		modFilter = strings.ToLower(strings.TrimSpace(modFilter))
		filtered := make([]publicModelView, 0, len(models))
		for _, m := range models {
			if modFilter != "" && string(m.Modality) != modFilter {
				continue
			}
			filtered = append(filtered, m)
		}
		wrapPayload(map[string]any{"currency": cur, "models": filtered})

	case "get_model_spec":
		modelID, _ := args["model_id"].(string)
		modelID = strings.TrimSpace(modelID)
		if modelID == "" {
			writeError(-32602, "model_id is required")
			return
		}
		models, cur := s.storefrontModels(r.Context())
		for _, m := range models {
			if m.ID == modelID {
				wrapPayload(map[string]any{"currency": cur, "model": m})
				return
			}
		}
		writeError(-32004, "model not found")

	case "list_api_operations":
		wrapPayload(map[string]any{"operations": discoveryOperations})
	case "list_plans":
		plans, err := s.storefrontPlans(r.Context())
		if err != nil {
			writeError(-32603, "could not list subscription plans")
			return
		}
		wrapPayload(map[string]any{"currency": plans.Currency, "plans_enabled": plans.PlansEnabled, "plans": plans.Plans})

	default:
		writeError(-32601, "unknown tool: "+name)
	}
}

var discoveryOperations = []struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Description string `json:"description"`
}{
	{"post", "/v1/rerank", "Rank documents by relevance"},
	{"post", "/v1/embeddings", "Produce embeddings"},
	{"post", "/v1beta/models/{model}:embedContent", "Produce a content embedding"},
	{"post", "/v1beta/models/{model}:batchEmbedContents", "Produce multiple content embeddings"},
	{"post", "/v1/images/edits", "Edit images using JSON or multipart form data"},
	{"post", "/v1/audio/transcriptions", "Transcribe audio uploaded as multipart form data"},
	{"post", "/v1/audio/translations", "Translate audio uploaded as multipart form data"},
	{"post", "/v1/audio/generations", "Submit an asynchronous audio generation task"},
	{"post", "/v1/audio/music", "Submit an asynchronous music generation task"},
	{"get", "/v1/audio/music/{id}", "Get music generation status and freshly signed media URL"},
	{"delete", "/v1/audio/music/{id}", "Cancel active music generation"},
	{"post", "/v1/audio/music/transcriptions", "Submit an asynchronous music transcription task (multipart upload or audio_asset_id)"},
	{"get", "/v1/audio/music/transcriptions/{id}", "Get music transcription status, metadata, and freshly signed output URLs"},
	{"delete", "/v1/audio/music/transcriptions/{id}", "Cancel active music transcription task"},
	{"post", "/v1/videos/dubbing", "Submit an asynchronous video dubbing (prep/mix) or visual lip-sync task"},
	{"get", "/v1/videos/{id}", "Get video generation status"},
	{"delete", "/v1/videos/{id}", "Cancel active video generation"},
	{"get", "/v1/videos/{id}/content", "Stream hosted video bytes"},
	{"head", "/v1/videos/{id}/content", "Get hosted video metadata"},
}
