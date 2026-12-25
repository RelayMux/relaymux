package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestGeminiImageHostedDimensionsAndBilling(t *testing.T) {
	for _, tc := range []struct {
		name, size, nativeRatio, ratio string
		width, height, status          int
		errorCode, guarantee           string
	}{
		{"exact square", "1024x1024", "", "1:1", 1024, 1024, http.StatusOK, "", "exact_pixels"},
		{"wide image rejected for square", "1024x1024", "", "1:1", 1376, 768, http.StatusBadGateway, "image_dimensions_mismatch", ""},
		{"wrong square tier rejected", "1024x1024", "", "1:1", 512, 512, http.StatusBadGateway, "image_dimensions_mismatch", ""},
		{"wide ratio with rounded pixels", "1344x768", "", "16:9", 1376, 768, http.StatusOK, "", "aspect_ratio"},
		{"conflict rejected before submission", "1024x1024", "16:9", "", 0, 0, http.StatusBadRequest, "invalid_image_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pngBytes bytes.Buffer
			if tc.width != 0 {
				if err := png.Encode(&pngBytes, image.NewNRGBA(image.Rect(0, 0, tc.width, tc.height))); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body struct {
					GenerationConfig struct {
						ImageConfig map[string]string `json:"imageConfig"`
					} `json:"generationConfig"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.GenerationConfig.ImageConfig["aspectRatio"] != tc.ratio ||
					body.GenerationConfig.ImageConfig["imageSize"] != "1K" {
					t.Error("the serialized upstream request did not contain the expected ratio and tier", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"%s"}}]}}]}`,
					base64.StdEncoding.EncodeToString(pngBytes.Bytes()))
			}))
			defer upstream.Close()

			srv, st, user, token := setupGeminiImageAPI(t, upstream.URL)
			payload := map[string]string{"model": "square-fixture", "prompt": "still life", "size": tc.size}
			if tc.nativeRatio != "" {
				payload["aspect_ratio"] = tc.nativeRatio
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("image response status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			wantBalance, wantCalls, wantAssets, wantState := int64(10_000_000), int64(1), 0, domain.TaskFailed
			if tc.status == http.StatusOK {
				wantBalance, wantAssets, wantState = 9_950_000, 1, domain.TaskCompleted
				assertGeminiHostedPNG(t, srv, rec, tc.guarantee, tc.width, tc.height)
			} else if strings.Contains(rec.Body.String(), "/v1/media/") {
				t.Fatal("failed request included a media delivery URL")
			}
			if tc.status == http.StatusBadRequest {
				wantCalls = 0
			}
			if got := calls.Load(); got != wantCalls {
				t.Fatalf("upstream calls %d, want %d", got, wantCalls)
			}
			ctx := t.Context()
			updated, err := st.GetUserByID(ctx, user.ID)
			if err != nil || updated.BalanceMicro != wantBalance || updated.HeldMicro != 0 {
				t.Fatalf("balance or hold mismatch: balance=%d held=%d err=%v", updated.BalanceMicro, updated.HeldMicro, err)
			}
			tasks, err := st.ListAsyncTasks(ctx, user.ID, "", 2)
			if err != nil || len(tasks) != 1 {
				t.Fatalf("unexpected task state: count=%d err=%v", len(tasks), err)
			}
			if tasks[0].Status != wantState || tasks[0].ErrorCode != tc.errorCode {
				t.Fatalf("unexpected task status/code: %s / %s", tasks[0].Status, tasks[0].ErrorCode)
			}
			assets, err := st.ListMediaAssetsByTask(ctx, user.ID, tasks[0].ID, time.Now())
			if err != nil || len(assets) != wantAssets {
				t.Fatalf("unexpected deliverable assets: count=%d err=%v", len(assets), err)
			}
		})
	}
}

func setupGeminiImageAPI(t *testing.T, upstream string) (*Server, *store.Store, domain.User, string) {
	t.Helper()
	var mu sync.Mutex
	objects := make(map[string][]byte)
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			objects[r.URL.Path] = data
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(s3.Close)
	srv, st := openM5PortalTestServer(t)
	ctx := t.Context()
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{Revision: 0, BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3.URL, Region: "auto", Bucket: "img-bucket",
		AccessKeyID: "fixture-s3-id", SecretAccessKey: "fixture-s3-key", ForcePathStyle: true,
	}, false); err != nil {
		t.Fatal(err)
	}
	user, token := p0aUser(t, srv)
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "Image fixture", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: upstream, APIKey: "fixture-image-key", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "square-fixture", DisplayName: "Image fixture", Modality: domain.ModalityImage, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingItems, MinHoldMicro: 100_000, Enabled: true,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"images","basis":1,"tiers":[{"price_micro":50000}]}]}`,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "square-fixture", ProviderID: prov.ID, UpstreamModel: "nano-banana-3", PluginID: "gemini-image", Enabled: true,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"images","basis":1,"tiers":[{"price_micro":20000}]}]}`,
	}); err != nil {
		t.Fatal(err)
	}
	return srv, st, user, token
}

func assertGeminiHostedPNG(t *testing.T, srv *Server, rec *httptest.ResponseRecorder, guarantee string, w, h int) {
	t.Helper()
	var body struct {
		Dimensions struct {
			Guarantee string `json:"guarantee"`
		} `json:"image_dimensions"`
		Data []struct {
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Dimensions.Guarantee != guarantee || len(body.Data) != 1 {
		t.Fatal("missing image dimensions contract or delivery", err)
	}
	item := body.Data[0]
	if item.Width != w || item.Height != h || !strings.HasPrefix(item.URL, "/v1/media/") {
		t.Fatal("missing hosted URL or verified dimensions")
	}
	download := httptest.NewRecorder()
	srv.ServeHTTP(download, httptest.NewRequest(http.MethodGet, item.URL, nil))
	decoded, err := png.Decode(download.Body)
	if download.Code != http.StatusOK || err != nil || decoded.Bounds().Dx() != w || decoded.Bounds().Dy() != h {
		t.Fatalf("downloaded PNG did not decode as %dx%d: HTTP %d, err=%v", w, h, download.Code, err)
	}
}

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
