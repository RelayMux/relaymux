package store

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestReferencePublicationParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseReferencePublication(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseReferencePublication(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseReferencePublication(t *testing.T, st *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "reviewer"}
	now := time.Now().UTC().Truncate(time.Second)
	oldest := now.Add(-48 * time.Hour)
	model, err := st.UpsertModel(ctx, domain.Model{ID: "priced", BillingMode: domain.BillingPerToken, InputMicroPer1M: 4_800_000})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{ID: "test", Name: "Test", BaseURL: "https://example.test", ProtocolType: domain.ProtocolOpenAIChat})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "provider-alias"})
	if err != nil {
		t.Fatal(err)
	}
	key := domain.ReferenceKey{Vendor: "openai", Model: "official-v1", Region: "global", ServiceTier: "standard",
		Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}
	seed := func(digest string, price int64) string {
		t.Helper()
		id := domain.PriceSourceOpenAIStandard
		_, lease, err := st.ClaimReferenceSource(ctx, id, now, time.Minute, true)
		if err != nil {
			t.Fatal(err)
		}
		err = st.CompleteReferenceSource(ctx, id, lease, now, now.Add(time.Hour), ReferenceCheck{
			Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
			Prices:  []domain.ReferencePrice{{ReferenceKey: key, State: "priced", PriceMicro: price, Basis: 1_000_000}},
		})
		if err != nil {
			t.Fatal(err)
		}
		source, err := st.ReferenceSource(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.VerifyReferenceEffective(ctx, actor, source.LatestID, digest, "verified source", oldest, now.Unix()); err != nil {
			t.Fatal(err)
		}
		return source.LatestID
	}
	first := seed(strings.Repeat("a", 64), 8_000_000)
	retail := domain.ReferencePublication{Purpose: domain.ReferenceRetail, TargetID: model.ID, TargetRevision: model.RetailRevision,
		Selector: key.Selector(), VersionID: first, Locked: true}
	cost := domain.ReferencePublication{Purpose: domain.ReferenceProcurement, TargetID: route.ID, TargetRevision: route.CostRevision,
		Selector: key.Selector(), VersionID: first}
	submit := func(at time.Time, items ...domain.ReferencePublication) (domain.ReferenceBatch, error) {
		return st.SubmitReferenceBatch(ctx, actor, domain.ReferenceBatch{Reason: "publishing test reference", EffectiveAt: at.Unix(),
			Items: items}, now, oldest, nil)
	}
	typo := cost
	typo.Selector.Model = route.UpstreamModel
	if _, err := submit(now, retail, typo); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("alias accepted or batch failed unexpectedly: %v", err)
	}
	if _, err := st.ActiveReference(ctx, retail.Purpose, retail.TargetID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("partial batch publication: %v", err)
	}
	rb, err := submit(now, retail)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := submit(now, cost)
	if err != nil {
		t.Fatal(err)
	}
	assertActive := func(item domain.ReferencePublication, batch, version string) {
		t.Helper()
		active, err := st.ActiveReference(ctx, item.Purpose, item.TargetID)
		if err != nil || active.BatchID != batch || active.VersionID != version {
			t.Fatalf("active binding %+v: %v", active, err)
		}
	}
	assertActive(retail, rb.ID, first)
	assertActive(cost, cb.ID, first)
	second := seed(strings.Repeat("b", 64), 9_000_000)
	retail.VersionID, retail.PreviousID = second, rb.ID
	cost.VersionID, cost.PreviousID = second, cb.ID
	if _, err := submit(now, retail, cost); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("locked scope did not block batch: %v", err)
	}
	scheduled, err := submit(now.Add(time.Minute), cost)
	if err != nil || scheduled.PublishedAt != 0 {
		t.Fatalf("schedule %+v: %v", scheduled, err)
	}
	assertActive(cost, cb.ID, first)
	third := seed(strings.Repeat("c", 64), 10_000_000)
	if err := st.ActivateReferenceBatch(ctx, scheduled.ID, now.Add(time.Minute), oldest, nil); err != nil {
		t.Fatal(err)
	}
	record, err := st.ReferenceBatch(ctx, scheduled.ID)
	if err != nil || record.Failure == "" || record.PublishedAt != 0 {
		t.Fatalf("stale schedule did not fail visibly: %+v %v", record, err)
	}
	cost.VersionID = third
	next, err := submit(now, cost)
	if err != nil {
		t.Fatal(err)
	}
	assertActive(cost, next.ID, third)
	assertActive(retail, rb.ID, first)
	cost.VersionID, cost.PreviousID, cost.RestoreID = first, next.ID, cb.ID
	restored, err := submit(now, cost)
	if err != nil {
		t.Fatal(err)
	}
	assertActive(cost, restored.ID, first)
	got, err := st.GetModel(ctx, model.ID)
	if err != nil || got.InputMicroPer1M != model.InputMicroPer1M || got.RetailRevision != model.RetailRevision {
		t.Fatalf("reference publication changed legacy retail: %+v %v", got, err)
	}
}
