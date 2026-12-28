package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
	"modernc.org/sqlite"
)

func TestP0HotPathSQLCountsAndInstantRevocation(t *testing.T) {
	ctx := context.Background()
	srv, st := openM1TestServer(t)

	// Setup via InitializeFirstAdmin (mimics /setup) and ensure hot caches do not return 409 afterward.
	if _, err := st.ResolveBrandByHost(ctx, "gateway.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LedgerCurrency(ctx); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("SetupPass123!")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.InitializeFirstAdmin(ctx, store.FirstAdminParams{
		Email:        "p0admin@relaymux.test",
		PasswordHash: hash,
		BrandName:    "P0Gateway",
		BaseCurrency: domain.USD,
	})
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-p0","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer upstream.Close()

	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "p0-upstream",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        upstream.URL,
		APIKey:         "sk-upstream",
		TimeoutMs:      10000,
		MaxConcurrency: 10,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	model, err := st.UpsertModel(ctx, domain.Model{
		ID:               "gpt-4o",
		DisplayName:      "GPT-4o",
		Modality:         domain.ModalityLLM,
		InputMicroPer1M:  1_000_000,
		OutputMicroPer1M: 2_000_000,
		Enabled:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:       model.ID,
		ProviderID:    prov.ID,
		UpstreamModel: "gpt-4o",
		Priority:      1,
		Weight:        100,
		Enabled:       true,
	}); err != nil {
		t.Fatal(err)
	}

	user, err := srv.AuthService().CreateUser(ctx, "p0user@relaymux.test", "UserPass123!", domain.RoleUser, 100_000_000)
	if err != nil {
		t.Fatal(err)
	}
	key, rawKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "p0-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var totalSelects int64
	reads := make(map[string]int64)
	updates := make(map[string]int64)
	conn, err := st.SQLDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, table, col, _, _ string) sqlite.AuthorizerReturnCode {
			mu.Lock()
			defer mu.Unlock()
			switch action {
			case sqlite.AuthSelect:
				totalSelects++
			case sqlite.AuthRead:
				reads[table]++
			case sqlite.AuthUpdate:
				updates[table+"."+col]++
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	resetCounts := func() {
		mu.Lock()
		totalSelects = 0
		clear(reads)
		clear(updates)
		mu.Unlock()
	}

	sendOpenAI := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
		req.Host = "gateway.test"
		req.Header.Set("Authorization", "Bearer "+rawKey)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	sendGemini := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1beta/models/gpt-4o:generateContent", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
		req.Host = "gateway.test"
		req.Header.Set("x-goog-api-key", rawKey)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Warmup request #1 transitions provider health_status unknown -> healthy (also proves no 409 after InitializeFirstAdmin).
	if rec := sendOpenAI(); rec.Code != http.StatusOK {
		t.Fatalf("warmup #1 OpenAI status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Warmup request #2 repopulates hotRoutes with the healthy provider state.
	if rec := sendOpenAI(); rec.Code != http.StatusOK {
		t.Fatalf("warmup #2 OpenAI status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Assert warm-cache SQL read/write counts for both OpenAI and Gemini endpoints.
	selectCounts := make(map[string]int64)
	for _, tc := range []struct {
		name string
		call func() *httptest.ResponseRecorder
	}{
		{"openai", sendOpenAI},
		{"gemini", sendGemini},
	} {
		resetCounts()
		rec := tc.call()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s warm status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		mu.Lock()
		selectCounts[tc.name] = totalSelects
		zeroReadTables := []string{
			"brand_configs",
			"user_tier_overrides",
			"access_tiers",
			"settings",
			"ledger_currency_epochs",
			"reference_price_plans",
			"compute_deployments",
			"compute_calls",
			"model_routes",
			"providers",
			"guardrail_rules",
		}
		for _, tbl := range zeroReadTables {
			if reads[tbl] != 0 {
				t.Errorf("%s warm request read %q %d times, want 0", tc.name, tbl, reads[tbl])
			}
		}
		// LatestFX negative lookup is cached (0 SELECTs); at most 1 FK planner check occurs inside StartAttempt on supplier_attempts.fx_id.
		if reads["fx_rates"] > 1 {
			t.Errorf("%s warm request read fx_rates %d times, want <= 1 (FK check only)", tc.name, reads["fx_rates"])
		}
		// Only transactional checks inside HoldBalance read models (id, retail_revision) and active_reference_price_plans (model_id, revision).
		if reads["models"] != 2 {
			t.Errorf("%s warm request read models %d columns, want 2 (HoldBalance retail_revision check only)", tc.name, reads["models"])
		}
		if reads["active_reference_price_plans"] != 2 {
			t.Errorf("%s warm request read active_reference_price_plans %d columns, want 2 (HoldBalance plan revision check only)", tc.name, reads["active_reference_price_plans"])
		}
		if updates["user_subscriptions.status"] != 0 {
			t.Errorf("%s warm request updated user_subscriptions.status %d times, want 0", tc.name, updates["user_subscriptions.status"])
		}
		if updates["api_keys.last_used_at"] != 0 {
			t.Errorf("%s warm request synchronously updated api_keys.last_used_at %d times, want 0", tc.name, updates["api_keys.last_used_at"])
		}
		t.Logf("%s warm request total SELECTs=%d reads=%v updates=%v", tc.name, totalSelects, reads, updates)
		mu.Unlock()
	}
	if selectCounts["gemini"] != selectCounts["openai"] {
		t.Fatalf("Gemini warm SELECT count (%d) != OpenAI (%d); double auth regression?", selectCounts["gemini"], selectCounts["openai"])
	}

	// Verify immediate key pause/revocation and user disable bypass hot auth cache instantly.
	if _, err := st.AdminSetAPIKeyStatus(ctx, actor, key.ID, domain.APIKeyStatusDisabled); err != nil {
		t.Fatal(err)
	}
	if rec := sendOpenAI(); rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled key returned %d, want 401", rec.Code)
	}
	if _, err := st.AdminSetAPIKeyStatus(ctx, actor, key.ID, domain.APIKeyStatusActive); err != nil {
		t.Fatal(err)
	}
	if rec := sendOpenAI(); rec.Code != http.StatusOK {
		t.Fatalf("re-enabled key returned %d, want 200", rec.Code)
	}
	if _, _, err := st.SetUserStatus(ctx, actor, user.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if rec := sendOpenAI(); rec.Code != http.StatusForbidden {
		t.Fatalf("disabled user returned %d, want 403", rec.Code)
	}
	if _, _, err := st.SetUserStatus(ctx, actor, user.ID, "active"); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if rec := sendGemini(); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key on Gemini returned %d, want 401", rec.Code)
	}
}
