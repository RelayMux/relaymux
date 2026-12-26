package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestLiveDiscoveryWhiteLabelFirewallAndBackupAdminAPI(t *testing.T) {
	var (
		s3Mu   sync.Mutex
		s3Objs = map[string][]byte{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/ops-bkp/")
		s3Mu.Lock()
		defer s3Mu.Unlock()
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			s3Objs[key] = b
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer s3Srv.Close()

	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "disc-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	srv, err := NewServer(st, nil, "0.3.0-m3", nil, WithEgressOptions(egress.Options{
		SSRF: egress.SSRFPolicy{AllowLoopback: true},
	}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	cookies, csrf := loginAdminHelper(t, srv)

	const secretVendorHost = "secret-vendor-internal.example"
	prov, _ := st.CreateProvider(ctx, domain.Provider{
		Name: "SecretSupplier", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://" + secretVendorHost, APIKey: "sk-sec", Enabled: true,
	})
	_, _ = st.UpsertModel(ctx, domain.Model{
		ID: "aurora-video-2", DisplayName: "Aurora Video 2", Modality: domain.ModalityVideo,
		BillingMode: domain.BillingPerCall, FixedMicro: 1_500_000, VisibleInStorefront: true, Enabled: true,
	})
	_, _ = st.UpsertModel(ctx, domain.Model{
		ID: "hidden-internal-model", DisplayName: "Hidden", Modality: domain.ModalityLLM,
		BillingMode: domain.BillingPerCall, FixedMicro: 100_000, VisibleInStorefront: false, Enabled: true,
	})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "aurora-video-2", ProviderID: prov.ID, UpstreamModel: "secret-upstream-v2", PluginID: "fal-video", Enabled: true,
	})

	// 1. Live /llms.txt reflects newly published storefront model and blocks hidden/forbidden words.
	llmsRec := httptest.NewRecorder()
	srv.ServeHTTP(llmsRec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if llmsRec.Code != http.StatusOK {
		t.Fatalf("GET /llms.txt = %d", llmsRec.Code)
	}
	llmsText := llmsRec.Body.String()
	if !strings.Contains(llmsText, "aurora-video-2") || strings.Contains(llmsText, "hidden-internal-model") {
		t.Fatalf("unexpected /llms.txt catalog filtering:\n%s", llmsText)
	}
	if forbiddenWhiteLabelKeyRe.MatchString(llmsText) || strings.Contains(llmsText, secretVendorHost) || strings.Contains(llmsText, "secret-upstream-v2") {
		t.Fatalf("white-label firewall violation in /llms.txt:\n%s", llmsText)
	}

	// 2. Live /openapi.json includes multimodal paths + ModelID enum + passes JSON firewall.
	oaRec := httptest.NewRecorder()
	srv.ServeHTTP(oaRec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if oaRec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json = %d", oaRec.Code)
	}
	oaRaw := oaRec.Body.String()
	var oaDecoded any
	if err := json.Unmarshal(oaRec.Body.Bytes(), &oaDecoded); err != nil {
		t.Fatalf("invalid openapi json: %v", err)
	}
	walkJSONKeys(t, "GET /openapi.json", oaDecoded, "$")
	if !strings.Contains(oaRaw, "aurora-video-2") || !strings.Contains(oaRaw, "/v1/videos") || !strings.Contains(oaRaw, "/v1/media/{id}") {
		t.Fatalf("openapi missing M3 paths or live model: %s", oaRaw)
	}
	oaMap := oaDecoded.(map[string]any)
	audioPost := oaMap["paths"].(map[string]any)["/v1/audio/generations"].(map[string]any)["post"].(map[string]any)
	if audioPost["requestBody"] == nil {
		t.Fatalf("openapi /v1/audio/generations missing requestBody: %+v", audioPost)
	}
	audioResponses := audioPost["responses"].(map[string]any)
	if audioResponses["202"] == nil || audioResponses["400"] == nil {
		t.Fatalf("openapi /v1/audio/generations missing 202/400 responses: %+v", audioResponses)
	}
	audioSchema := oaMap["components"].(map[string]any)["schemas"].(map[string]any)["AudioGenerationRequest"].(map[string]any)
	audioFormat := audioSchema["properties"].(map[string]any)["output_format"].(map[string]any)
	if audioFormat["default"] != "mp3" || !strings.Contains(strings.ToLower(audioFormat["description"].(string)), "mp3") {
		t.Fatalf("openapi AudioGenerationRequest output_format should recommend mp3: %+v", audioFormat)
	}
	if !strings.Contains(llmsText, "POST /v1/audio/generations") || !strings.Contains(llmsText, `"content"`) || !strings.Contains(llmsText, `"output_format":"mp3"`) {
		t.Fatalf("/llms.txt missing audio generations format hint:\n%s", llmsText)
	}
	if forbiddenWhiteLabelKeyRe.MatchString(oaRaw) || strings.Contains(oaRaw, secretVendorHost) {
		t.Fatalf("white-label leak in /openapi.json: %s", oaRaw)
	}

	// 3. Read-only POST /mcp (initialize, tools/list, tools/call list_models & get_model_spec, unknown method rejected).
	callMCP := func(payload string) string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /mcp status=%d body=%s", rec.Code, rec.Body.String())
		}
		var dec any
		if err := json.Unmarshal(rec.Body.Bytes(), &dec); err != nil {
			t.Fatalf("invalid mcp json: %v", err)
		}
		walkJSONKeys(t, "POST /mcp", dec, "$")
		if forbiddenWhiteLabelKeyRe.MatchString(rec.Body.String()) || strings.Contains(rec.Body.String(), secretVendorHost) {
			t.Fatalf("white-label leak in /mcp response: %s", rec.Body.String())
		}
		return rec.Body.String()
	}

	initResp := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if !strings.Contains(initResp, "protocolVersion") {
		t.Fatalf("unexpected mcp initialize: %s", initResp)
	}
	toolsResp := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if !strings.Contains(toolsResp, "list_api_operations") || !strings.Contains(toolsResp, "list_models") || !strings.Contains(toolsResp, "get_model_spec") || !strings.Contains(toolsResp, "list_plans") {
		t.Fatalf("unexpected mcp tools/list: %s", toolsResp)
	}
	modelsResp := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_models","arguments":{"modality":"video"}}}`)
	if !strings.Contains(modelsResp, "aurora-video-2") || strings.Contains(modelsResp, "hidden-internal-model") {
		t.Fatalf("unexpected mcp list_models: %s", modelsResp)
	}
	specResp := callMCP(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_model_spec","arguments":{"model_id":"aurora-video-2"}}}`)
	if !strings.Contains(specResp, "Aurora Video 2") {
		t.Fatalf("unexpected mcp get_model_spec: %s", specResp)
	}
	errResp := callMCP(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"delete_everything","arguments":{}}}`)
	if !strings.Contains(errResp, "-32601") {
		t.Fatalf("expected -32601 for unknown mcp tool, got %s", errResp)
	}

	operations := callMCP(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_api_operations"}}`)
	for _, path := range []string{"/v1/rerank", "/v1/images/edits", "/v1/audio/translations", "/v1/audio/generations", "/v1/audio/music", "/v1/videos/{id}/content"} {
		for _, content := range []string{llmsText, oaRaw, operations} {
			if !strings.Contains(content, path) {
				t.Fatalf("missing API discovery path %s", path)
			}
		}
	}
	// 4. Configure backup_s3 via Admin Settings and run manual backup via Admin API!
	setPayload, _ := json.Marshal(map[string]any{
		"revision": 0, "base_currency": "USD", "margin_floor_bps": 0, "sync_fx": false,
		"backup_s3": map[string]any{
			"enabled": true, "endpoint": s3Srv.URL, "region": "auto", "bucket": "ops-bkp",
			"access_key_id": "AKIA", "secret_access_key": "SECRET", "force_path_style": true,
		},
	})
	setRec := doAdminReq(t, srv, cookies, csrf, http.MethodPut, "/api/v1/admin/settings", string(setPayload))
	if setRec.Code != http.StatusOK {
		t.Fatalf("save backup_s3 settings = %d body=%s", setRec.Code, setRec.Body.String())
	}

	runRec := doAdminReq(t, srv, cookies, csrf, http.MethodPost, "/api/v1/admin/ops/backups/run", `{}`)
	if runRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/admin/ops/backups/run = %d body=%s", runRec.Code, runRec.Body.String())
	}
	listRec := doAdminReq(t, srv, cookies, csrf, http.MethodGet, "/api/v1/admin/ops/backups", "")
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"status":"completed"`) {
		t.Fatalf("GET /api/v1/admin/ops/backups = %d body=%s", listRec.Code, listRec.Body.String())
	}
}
