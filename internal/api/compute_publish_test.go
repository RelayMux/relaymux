package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestComputePublishRejectsStaleCatalogPreview(t *testing.T) {
	ctx := t.Context()
	cfg := store.Config{Driver: store.DriverSQLite, DSN: filepath.Join(t.TempDir(), "publish.db"), SecretKey: "fixture-compute-publish-secret-key"}
	st, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	fake := compute.NewFakeDriver("", "")
	server, err := NewServer(st, nil, "test", nil, WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(fake)))
	if err != nil {
		t.Fatal(err)
	}
	const password = "fixture-password-123!"
	admin, err := server.AuthService().CreateUser(ctx, "publish@example.test", password, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := server.AuthService().Login(ctx, admin.Email, password, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "Publish fixture", Driver: fake.Type(), Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "art-fake-publish", Name: "Publish fixture", Driver: fake.Type(), Modality: domain.ModalityAudio,
		Enabled: true, ProtocolPluginID: "fake-audio", Version: "1.0",
		ArtifactSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "publish", AppName: "publish", Driver: fake.Type(), ConnectionID: conn.ID, ArtifactID: art.ID,
		HealthStatus: "healthy", LifecycleState: domain.ComputeStateHealthy, BaseURL: "https://worker.example.test",
		InferenceSecret: "fixture-worker",
	})
	if err != nil {
		t.Fatal(err)
	}

	base := "/api/v1/admin/compute/deployments/" + dep.ID
	call := func(method, path string, payload any, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, base+path, bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		req.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, status, rec.Body)
		}
		return rec
	}
	assertConflict := func(t *testing.T, request compute.PublishRequest) {
		t.Helper()
		rec := call("POST", "/publish", request, http.StatusConflict)
		var payload struct {
			Error struct{ Code string } `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.Error.Code != "model_changed_since_preview" {
			t.Fatalf("missing stale preview code: %s", rec.Body)
		}
	}
	getPreview := func(id string) compute.PublishPreviewResult {
		t.Helper()
		rec := call("GET", "/publish-preview?model_id="+id, nil, http.StatusOK)
		var result compute.PublishPreviewResult
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	insert := func(id string) domain.Model {
		t.Helper()
		model, err := st.UpsertModel(ctx, domain.Model{ID: id, Modality: domain.ModalityAudio,
			BillingMode: domain.BillingPerCall, FixedMicro: 10000, VisibleInStorefront: true, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		return model
	}

	otherGateway, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = otherGateway.Close() })
	const cost = `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500}]}]}`
	exists := true
	for _, tc := range []struct {
		field string
		edit  func(*domain.Model)
	}{
		{"price", func(m *domain.Model) { m.FixedMicro = 20000 }},
		{"hold", func(m *domain.Model) { m.MinHoldMicro = 1900 }},
		{"access", func(m *domain.Model) { m.AccessMode = domain.AccessWhitelistOnly }},
		{"visibility", func(m *domain.Model) { m.VisibleInStorefront = false }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			model := insert(tc.field)
			preview := getPreview(model.ID)
			if preview.MatchedModel == nil || preview.ModelFingerprint == "" {
				t.Fatal("missing selected model preview")
			}
			if _, err := st.GetModel(ctx, model.ID); err != nil {
				t.Fatal(err)
			}
			tc.edit(&model)
			if _, err := otherGateway.UpsertModel(ctx, model); err != nil {
				t.Fatal(err)
			}
			assertConflict(t, compute.PublishRequest{ModelID: model.ID, CostSpecJSON: cost, ExpectExistingModel: &exists,
				ExpectedModelFingerprint: preview.ModelFingerprint})
			routes, err := st.ListRoutesForModel(ctx, model.ID, false)
			if err != nil || len(routes) != 0 {
				t.Fatalf("stale publish changed routes: %v, %v", routes, err)
			}
		})
	}
	if preview := getPreview("created-concurrently"); preview.MatchedModel != nil {
		t.Fatal("new model unexpectedly exists")
	}
	insert("created-concurrently")
	missing := false
	assertConflict(t, compute.PublishRequest{ModelID: "created-concurrently", CostSpecJSON: cost, ExpectExistingModel: &missing, FixedMicro: 20000})
	fresh := getPreview("price")
	rec := call("POST", "/publish", compute.PublishRequest{ModelID: "price", CostSpecJSON: cost, ExpectExistingModel: &exists,
		ExpectedModelFingerprint: fresh.ModelFingerprint}, http.StatusOK)
	var result compute.PublishResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Deployment.LifecycleState != domain.ComputeStatePublished ||
		result.Model.FixedMicro != 20000 {
		t.Fatalf("fresh preview did not publish with updated retail: %s", rec.Body)
	}
}
