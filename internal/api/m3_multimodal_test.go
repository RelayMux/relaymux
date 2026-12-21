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

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestMultimodalEndpointsKeyless401AndSyncImageFlow(t *testing.T) {
	// Mock SigV4 S3 server.
	var s3Mu sync.Mutex
	s3Objs := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/img-bucket/")
		s3Mu.Lock()
		defer s3Mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			s3Objs[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := s3Objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(b)
		}
	}))
	defer s3Srv.Close()

	// Mock OpenAI images upstream returning a vendor URL.
	var upSrv *httptest.Server
	upSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/images/generations":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"created":1765800000,"data":[{"url":"` + upSrv.URL + `/vendor-secret-cdn/pic.png","revised_prompt":"Clean Studio"}]}`))
		case "/vendor-secret-cdn/pic.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNG-WHITE-LABEL-BYTES"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upSrv.Close()

	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "mm-api-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	_, _ = st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{Revision: 0, BaseCurrency: domain.USD})
	_, _ = st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3Srv.URL, Region: "auto", Bucket: "img-bucket",
		AccessKeyID: "AKIA", SecretAccessKey: "SECRET", ForcePathStyle: true,
	}, false)

	srv, err := NewServer(st, nil, "0.3.0-m3", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithMultimodalOptions(multimodal.WithAllowHTTPWebhook(true)),
	)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1. Keyless 401 probe guard on EVERY M3 data-plane endpoint.
	if err := srv.AuthService().BootstrapAdmin(ctx, "probe@relaymux.test", "ProbeAdmin123!"); err != nil {
		t.Fatal(err)
	}
	for _, ep := range [][2]string{
		{http.MethodPost, "/v1/images/generations"},
		{http.MethodPost, "/v1/images/edits"},
		{http.MethodPost, "/v1/videos"},
		{http.MethodGet, "/v1/videos/unknown"},
		{http.MethodGet, "/v1/videos/unknown/content"},
		{http.MethodHead, "/v1/videos/unknown/content"},
		{http.MethodDelete, "/v1/videos/unknown"},
		{http.MethodPost, "/v1/audio/speech"},
		{http.MethodPost, "/v1/audio/generations"},
		{http.MethodPost, "/v1/audio/transcriptions"},
		{http.MethodPost, "/v1/audio/translations"},
		{http.MethodPost, "/v1/rerank"},
		{http.MethodGet, "/v1/tasks"},
		{http.MethodGet, "/v1/tasks/tsk_missing"},
		{http.MethodPost, "/v1/tasks/tsk_missing/cancel"},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(ep[0], ep[1], bytes.NewBufferString(`{"model":"any"}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without key = %d, want 401", ep[0], ep[1], rec.Code)
		}
	}

	// 2. Provision user, API key, image model & route bound to builtin openai-images plugin.
	u, _ := st.CreateUser(ctx, domain.User{Email: "img@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	_, _ = st.AdjustUserBalance(ctx, u.ID, 10_000_000, "topup", "seed", "seed-img")
	_, rawKey, err := srv.AuthService().CreateAPIKeyWithOptions(ctx, auth.CreateAPIKeyInput{UserID: u.ID, Name: "k", AllowedModels: []string{"*"}})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	prov, _ := st.CreateProvider(ctx, domain.Provider{
		Name: "OpenAI Img", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: upSrv.URL + "/v1", APIKey: "sk-up-img", Enabled: true,
	})
	_, _ = st.UpsertModel(ctx, domain.Model{
		ID: "flux-image-1", DisplayName: "Flux Image", Modality: domain.ModalityImage,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingItems, MinHoldMicro: 100_000,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"images","basis":1,"tiers":[{"price_micro":50000}]}]}`,
		Enabled:        true,
	})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "flux-image-1", ProviderID: prov.ID, UpstreamModel: "gpt-image-1",
		PluginID: "openai-images", CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"images","basis":1,"tiers":[{"price_micro":20000}]}]}`,
		Enabled: true,
	})

	// 3. Call POST /v1/images/generations -> 200 OK with white-label /v1/media/ signed URL!
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{"model":"flux-image-1","prompt":"minimalist studio","n":1}`))
	req.Header.Set("Authorization", "Bearer "+rawKey)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/images/generations = %d body=%s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	for _, leak := range []string{upSrv.URL, "vendor-secret-cdn", "provider", "upstream", "cost", "route", "proxy", "margin"} {
		if strings.Contains(strings.ToLower(bodyStr), strings.ToLower(leak)) {
			t.Fatalf("image response leaked %q: %s", leak, bodyStr)
		}
	}

	var imgResp struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &imgResp)
	if len(imgResp.Data) != 1 || !strings.HasPrefix(imgResp.Data[0].URL, "/v1/media/") {
		t.Fatalf("expected white-label /v1/media/ url, got %+v", imgResp)
	}

	// 4. Fetch the white-label signed media URL directly and verify exact PNG bytes!
	mRec := httptest.NewRecorder()
	srv.ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, imgResp.Data[0].URL, nil))
	if mRec.Code != http.StatusOK || mRec.Body.String() != "PNG-WHITE-LABEL-BYTES" {
		t.Fatalf("GET signed media = %d body=%q", mRec.Code, mRec.Body.String())
	}

	// 5. Verify exact billing: 1 image * 50,000 micro charged -> balance 9,950,000, held 0!
	uAfter, _ := st.GetUserByID(ctx, u.ID)
	if uAfter.BalanceMicro != 9_950_000 || uAfter.HeldMicro != 0 {
		t.Fatalf("expected balance=9950000 held=0, got bal=%d held=%d", uAfter.BalanceMicro, uAfter.HeldMicro)
	}

	// 6. GET /v1/tasks lists the completed task with zero leaked internal terms.
	tReq := httptest.NewRequest(http.MethodGet, "/v1/tasks", nil)
	tReq.Header.Set("Authorization", "Bearer "+rawKey)
	tRec := httptest.NewRecorder()
	srv.ServeHTTP(tRec, tReq)
	if tRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/tasks = %d body=%s", tRec.Code, tRec.Body.String())
	}
	tBody := strings.ToLower(tRec.Body.String())
	for _, leak := range []string{"provider", "upstream", "cost", "route", "proxy", "margin"} {
		if strings.Contains(tBody, leak) {
			t.Fatalf("GET /v1/tasks leaked %q: %s", leak, tBody)
		}
	}
}
