package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestPublicPriceReferenceCatalog(t *testing.T) {
	_, st := openM1TestServer(t)
	ctx := t.Context()
	const buyerEmail = "catalog-buyer@example.test"
	resolver := func(_ context.Context, user domain.User, model domain.Model, _ domain.Currency) (*pricing.Book, error) {
		if user.Email != buyerEmail || model.ID != "verified" {
			return nil, nil
		}
		micro := int64(30_000)
		return &pricing.Book{Version: 1, Items: []pricing.Item{{Meter: pricing.Input, Basis: 1_000_000, Tiers: []pricing.Tier{{Price: &micro}}}}}, nil
	}
	srv, err := NewServer(st, nil, "catalog-test", nil, WithExclusivePricingResolver(resolver))
	if err != nil {
		t.Fatal(err)
	}
	cookies, csrf := loginAdminHelper(t, srv)
	actor := domain.Actor{UserID: "catalog-fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	input := domain.ReferenceKey{Vendor: "openai", Model: "full", Region: "global", ServiceTier: "standard",
		Modality: "text", Meter: string(pricing.Input), Unit: "token", Currency: domain.USD}
	output, partial := input, input
	output.Meter, partial.Model = string(pricing.Output), "partial"
	short, long := input, input
	short.Model, short.Context, short.ContextLimit = "context", "short", 10000
	long.Model, long.Context, long.ContextLimit = "context", "long", 10000
	rows := []domain.ReferencePrice{
		{ReferenceKey: input, State: "priced", PriceMicro: 120_000, Basis: 1_000_000},
		{ReferenceKey: output, State: "priced", PriceMicro: 300_000, Basis: 1_000_000},
		{ReferenceKey: partial, State: "priced", PriceMicro: 120_000, Basis: 1_000_000},
		{ReferenceKey: short, State: "priced", PriceMicro: 120_000, Basis: 1_000_000},
		{ReferenceKey: long, State: "priced", PriceMicro: 190_000, Basis: 1_000_000},
	}
	v := seedCatalogReference(t, st, domain.PriceSourceOpenAIStandard, "a", rows, now)
	if err := st.VerifyReferenceEffective(ctx, actor, v, strings.Repeat("a", 64), "official fixture", now.Add(-time.Hour), now.Unix()); err != nil {
		t.Fatal(err)
	}
	models := map[string]domain.Model{}
	for _, id := range []string{"verified", "partial", "unreviewed", "discovery", "stale", "future", "internal-only", "tier-mismatch", "context"} {
		m := domain.Model{ID: id, Enabled: true, VisibleInStorefront: true, AccessMode: domain.AccessPublic, Modality: domain.ModalityLLM,
			BillingMode: domain.BillingPerToken, InputMicroPer1M: 60_000, OutputMicroPer1M: 120_000}
		if id == "tier-mismatch" || id == "context" {
			m.BillingMode = domain.BillingItems
			m.RetailSpecJSON = `{"v":1,"items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"through":10000,"price_micro":1},{"through":0,"price_micro":2}]}]}`
		}
		saved, err := st.UpsertModel(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		models[id] = saved
	}
	const batchID = "prb_catalog_fixture"
	// Seed defensive cases below the publication API, which normally rejects them.
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := st.SQLDB().ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	bindings, err := json.Marshal(domain.ReferenceBatch{Reason: "catalog fixture", Items: []domain.ReferencePublication{
		{Purpose: domain.ReferenceRetail, TargetID: "verified", TargetRevision: models["verified"].RetailRevision, VersionID: v, Selector: input.Selector()},
		{Purpose: domain.ReferenceRetail, TargetID: "partial", TargetRevision: models["partial"].RetailRevision, VersionID: v, Selector: partial.Selector()},
		{Purpose: domain.ReferenceRetail, TargetID: "context", TargetRevision: models["context"].RetailRevision, VersionID: v, Selector: short.Selector()},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doAdminReq(t, srv, cookies, csrf, http.MethodPost, referenceAdminPath+"/batches", string(bindings)); rec.Code != http.StatusCreated {
		t.Fatalf("publish retail fixtures: %d %s", rec.Code, rec.Body)
	}
	other := seedCatalogReference(t, st, domain.PriceSourceLiteLLM, "b", rows, now)
	future := seedCatalogReference(t, st, domain.PriceSourceOpenAIStandard, "c", rows, now.Add(time.Second))
	missing := seedCatalogReference(t, st, domain.PriceSourceOpenAIStandard, "d", rows, now.Add(2*time.Second))
	exec(`INSERT INTO price_reference_batches (id, actor_id, reason, effective_at, published_at, items_json) VALUES (?,?,?,?,?,?)`,
		batchID, actor.UserID, "catalog guards", now.Unix(), now.Unix(), "[]")
	for _, id := range []string{other, future} {
		effective := now.Unix()
		if id == future {
			effective = now.Add(time.Hour).Unix()
		}
		exec(`INSERT INTO price_reference_reviews (version_id, actor_id, reason, reviewed_at, effective_at) VALUES (?,?,?,?,?)`, id, actor.UserID, "fixture", now.Unix(), effective)
	}
	for _, fixture := range []struct {
		id, version string
		purpose     domain.ReferencePurpose
		increment   int64
	}{
		{"unreviewed", missing, domain.ReferenceRetail, 0},
		{"discovery", other, domain.ReferenceRetail, 0},
		{"stale", v, domain.ReferenceRetail, 1},
		{"future", future, domain.ReferenceRetail, 0},
		{"internal-only", v, domain.ReferenceProcurement, 0},
		{"tier-mismatch", v, domain.ReferenceRetail, 0},
	} {
		pin := domain.ReferencePublication{Purpose: fixture.purpose, TargetID: fixture.id, TargetRevision: models[fixture.id].RetailRevision + fixture.increment,
			VersionID: fixture.version, Selector: input.Selector()}
		raw, err := json.Marshal(pin)
		if err != nil {
			t.Fatal(err)
		}
		// The indexed version has a review; this exercises safety on untrusted binding content separately.
		exec(`INSERT INTO active_price_references (purpose, target_id, batch_id, version_id, binding_json) VALUES (?,?,?,?,?)`,
			pin.Purpose, pin.TargetID, batchID, v, string(raw))
	}
	check := func(path, token string, exclusive bool) {
		t.Helper()
		rec := m5PortalRequest(t, srv, http.MethodGet, path, "", token, "", "", nil, http.StatusOK)
		var result struct {
			Data []struct {
				ID        string                  `json:"id"`
				Site      catalogPricing          `json:"site_pricing"`
				Official  *officialPriceReference `json:"official_reference"`
				Exclusive *catalogPricing         `json:"exclusive_pricing"`
			} `json:"data"`
		}
		m5Decode(t, rec.Body.String(), &result)
		var raw any
		m5Decode(t, rec.Body.String(), &raw)
		walkJSONKeys(t, path, raw, "$")
		for _, private := range []string{"version_id", "batch_id", "multiplier", "prv_", "prb_"} {
			if strings.Contains(rec.Body.String(), private) {
				t.Fatalf("%s leaked %q", path, private)
			}
		}
		if len(result.Data) != len(models) {
			t.Fatalf("expected all %d fixture models, got %d", len(models), len(result.Data))
		}
		for _, item := range result.Data {
			if item.ID == "verified" || item.ID == "partial" {
				want := 2
				if item.ID == "partial" {
					want = 1
				}
				ref := item.Official
				if ref == nil || ref.Currency != domain.USD || ref.SourceName != "OpenAI" || ref.SourceURL == "" ||
					!ref.UpdatedAt.Equal(now) || len(ref.Items) != want || ref.Items[0].Meter != pricing.Input || ref.Items[0].Tiers[0].Price != 120_000 {
					t.Fatalf("bad reference for %s: %+v", item.ID, ref)
				}
				if item.Site.Currency != domain.CNY || len(item.Site.Items) != 2 || item.Site.Items[1].Tiers[0].Price != 120_000 {
					t.Fatalf("bad site pricing: %+v", item.Site)
				}
				if want == 2 && (ref.Items[1].Meter != pricing.Output || ref.Items[1].Tiers[0].Price != 300_000) {
					t.Fatalf("bad output price: %+v", ref.Items[1])
				}
			} else if item.ID == "context" {
				ref := item.Official
				if ref == nil || len(ref.Items) != 1 || ref.Items[0].Basis != 1_000_000 || len(ref.Items[0].Tiers) != 2 ||
					ref.Items[0].Tiers[0].Through != 10000 || ref.Items[0].Tiers[1].Price != 190_000 {
					t.Fatalf("bad context price: %+v", ref)
				}
			} else if item.Official != nil {
				t.Fatalf("unexpected reference for %s: %+v", item.ID, item.Official)
			}
			if exclusive && item.ID == "verified" {
				p := item.Exclusive
				if p == nil || p.Currency != domain.CNY || len(p.Items) != 1 || p.Items[0].Meter != pricing.Input || p.Items[0].Tiers[0].Price != 30_000 {
					t.Fatalf("bad exclusive pricing: %+v", p)
				}
			} else if item.Exclusive != nil {
				t.Fatalf("unexpected exclusive pricing for %s at %s", item.ID, path)
			}
		}
	}
	const pass = "CatalogPassword123!"
	for _, email := range []string{buyerEmail, "other-catalog-buyer@example.test"} {
		if _, err := srv.AuthService().CreateUser(ctx, email, pass, domain.RoleUser, 0); err != nil {
			t.Fatal(err)
		}
		token, _ := m5PortalLogin(t, srv, email, pass)
		check("/api/v1/public/models", token, false)
		check("/api/v1/portal/models", token, email == buyerEmail)
	}
	check("/api/v1/public/models", "", false)
	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/models", "", "", "", "", nil, http.StatusUnauthorized)
}

func seedCatalogReference(t *testing.T, st *store.Store, source, marker string, rows []domain.ReferencePrice, at time.Time) string {
	t.Helper()
	ctx := t.Context()
	_, lease, err := st.ClaimReferenceSource(ctx, source, at, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat(marker, 64)
	if err := st.CompleteReferenceSource(ctx, source, lease, at, at.Add(time.Minute), store.ReferenceCheck{
		Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1}, Prices: rows,
	}); err != nil {
		t.Fatal(err)
	}
	state, err := st.ReferenceSource(ctx, source)
	if err != nil || state.LatestID == "" {
		t.Fatal(state, err)
	}
	return state.LatestID
}
