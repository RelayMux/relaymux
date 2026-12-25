package compute

import (
	"errors"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestPublishPreviewExactMatchesAndPreservesRoutes(t *testing.T) {
	st, _, svc, _, _ := setupComputeTestEnv(t, NewFakeDriver("", ""))
	ctx := t.Context()
	actor := domain.Actor{UserID: "operator"}
	var artifact domain.ComputeArtifact
	for _, candidate := range BuiltinArtifacts() {
		if strings.Contains(candidate.RuntimeSpecJSON, `"model_id":"yue2"`) {
			artifact = candidate
			break
		}
	}
	if artifact.ID == "" {
		t.Fatal("missing YuE2 fixture")
	}
	if _, err := st.UpsertComputeArtifact(ctx, artifact); err != nil {
		t.Fatal(err)
	}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "Modal fixture", Driver: artifact.Driver, WorkspaceID: "ta-fixture", EnvironmentName: "stage", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "preview-yue2", AppName: "preview-yue2", Driver: artifact.Driver, ConnectionID: conn.ID,
		ArtifactID: artifact.ID, HealthStatus: "healthy", LifecycleState: domain.ComputeStateHealthy,
		BaseURL: "https://compute.example.test", InferenceSecret: "fixture-inference-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	preview := func(id string) PublishPreviewResult {
		t.Helper()
		result, err := svc.PublishPreview(ctx, dep.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	upsert := func(model domain.Model) domain.Model {
		t.Helper()
		result, err := st.UpsertModel(ctx, model)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	const cost = `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":500}]}]}`
	const retail = `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"through":60000,"price_micro":8000},{"price_micro":6000}]}]}`
	human := upsert(domain.Model{
		ID: "audio-with-human-pricing", DisplayName: artifact.Name,
		Modality: domain.ModalityAudio, BillingMode: domain.BillingItems, MinHoldMicro: 1733, RetailSpecJSON: retail,
		AccessMode: domain.AccessWhitelistOnly, Enabled: true,
	})
	if got := preview(""); got.MatchKind != "none" || got.MatchedModel != nil || len(got.CompatibleModels) != 1 {
		t.Fatalf("display name influenced resolution: %+v", got)
	}
	wrong := upsert(domain.Model{ID: "yue2", Modality: domain.ModalityVideo, FixedMicro: 10000, BillingMode: domain.BillingPerCall})
	if got := preview(""); got.MatchKind != "incompatible_exact" || got.MatchedModel != nil {
		t.Fatalf("incompatible exact match accepted: %+v", got)
	}
	if _, err := svc.Publish(ctx, actor, dep.ID, PublishRequest{ModelID: wrong.ID, CostSpecJSON: cost}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("publish accepted incompatible modality: %v", err)
	}
	wrong.Modality = domain.ModalityAudio
	upsert(wrong)
	if got := preview(""); got.MatchKind != "artifact_exact" || got.MatchedModel == nil || got.MatchedModel.ID != "yue2" {
		t.Fatalf("exact artifact match failed: %+v", got)
	}

	provider, err := st.CreateProvider(ctx, domain.Provider{
		Name: "Historical audio route", BaseURL: "https://old.example.test", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct{ upstream, cost string }{
		{"old-yue2", cost},
		{"call-price", `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100}]}]}`},
	} {
		if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: human.ID, ProviderID: provider.ID, UpstreamModel: fixture.upstream,
			Priority: 4, Weight: 17, Enabled: true, CostSpecJSON: fixture.cost}); err != nil {
			t.Fatal(err)
		}
	}
	selected := preview(human.ID)
	if selected.MatchedModel == nil || selected.ModelFingerprint == "" || selected.MinHoldMicro != 1733 ||
		len(selected.RetailItems) != 1 || selected.RetailItems[0].Tiers[1].Price != "6000" || selected.BaseCurrency != "USD" ||
		len(selected.ExistingRoutes) != 2 {
		t.Fatalf("incomplete review data: %+v", selected)
	}
	for _, route := range selected.ExistingRoutes {
		if route.CostCompatible != (route.CostSpecJSON == cost) || !route.Enabled || route.Priority != 4 ||
			route.Weight != 17 || route.ProviderName != provider.Name {
			t.Fatalf("incorrect route review: %+v", route)
		}
	}
	exists := true
	req := PublishRequest{ModelID: human.ID, ExpectExistingModel: &exists, ExpectedModelFingerprint: selected.ModelFingerprint,
		CostSpecJSON: cost, Priority: 22, Weight: 37, DisplayName: "ignored", AccessMode: domain.AccessPublic, VisibleInStorefront: true}
	first, err := svc.Publish(ctx, actor, dep.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Priority, req.Weight = 0, 0
	again, err := svc.Publish(ctx, actor, dep.ID, req)
	if err != nil || again.Route.ID != first.Route.ID || again.Route.Priority != 22 ||
		again.Route.Weight != 37 || again.Route.CostRevision != first.Route.CostRevision ||
		again.Provider.ID != first.Provider.ID {
		t.Fatalf("retry did not reuse the published route: %+v, %v", again.Route, err)
	}
	bound := preview("")
	if bound.MatchKind != "deployment_bound" || bound.MatchedModel == nil || *bound.MatchedModel != human || len(bound.ExistingRoutes) != 3 {
		t.Fatalf("bound model or directory settings changed: %+v", bound)
	}
	for _, route := range bound.ExistingRoutes {
		if route.ID != first.Route.ID && (!route.Enabled || route.Priority != 4 || route.Weight != 17 || route.DrainState != domain.RouteDrainActive) {
			t.Fatalf("adding a route modified preexisting routing: %+v", route)
		}
	}
}

func TestPublishPreviewNewModelRetry(t *testing.T) {
	st, _, svc, conn, art := setupComputeTestEnv(t, NewFakeDriver("", ""))
	ctx, actor := t.Context(), domain.Actor{UserID: "operator"}
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "new-model", AppName: "new-model", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: conn.Driver,
		BaseURL: "https://worker.example.test", InferenceSecret: "fixture-worker-key",
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	exists := false
	req := PublishRequest{ModelID: "brand-new", FixedMicro: 10000, MinHoldMicro: 2000, ExpectExistingModel: &exists,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500}]}]}`}
	first, err := svc.Publish(ctx, actor, dep.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	again, err := svc.Publish(ctx, actor, dep.ID, req)
	if err != nil || again.Route.ID != first.Route.ID || again.Provider.ID != first.Provider.ID {
		t.Fatalf("new model request was not replayable: %+v, %v", again.Route, err)
	}
}
