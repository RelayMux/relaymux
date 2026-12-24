package store

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestPriceReferenceStorageParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exercisePriceReferenceStorage(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exercisePriceReferenceStorage(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exercisePriceReferenceStorage(t *testing.T, s *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "reviewer"}
	now := time.Now().UTC().Truncate(time.Second)
	src := domain.PriceSourceOpenAIStandard
	if _, _, err := s.ClaimReferenceSource(ctx, src, now, time.Minute, false); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("scheduled sync enabled by default: %v", err)
	}
	if err := s.SetReferenceSourceEnabled(ctx, actor, src, true); err != nil {
		t.Fatal(err)
	}
	_, initial, err := s.ClaimReferenceSource(ctx, src, now, time.Minute, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.ClaimReferenceSource(ctx, src, now, time.Minute, true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second worker obtained live lease: %v", err)
	}
	now = now.Add(time.Minute)
	_, replacement, err := s.ClaimReferenceSource(ctx, src, now, time.Minute, false)
	if err != nil || replacement == initial {
		t.Fatalf("lease not reclaimed: %v", err)
	}
	digest := strings.Repeat("a", 64)
	check := ReferenceCheck{Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
		Prices: []domain.ReferencePrice{{ReferenceKey: domain.ReferenceKey{Model: "exact-v1", Currency: domain.USD}, State: "priced", PriceMicro: 1, Basis: 1}}}
	if err = s.CompleteReferenceSource(ctx, src, initial, now, now.Add(time.Hour), check); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expired worker wrote a candidate: %v", err)
	}
	if err = s.CompleteReferenceSource(ctx, src, replacement, now, now.Add(time.Hour), check); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ClaimReferenceSource(ctx, src, now, time.Minute, false); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("scheduled source ran before next check: %v", err)
	}
	state, err := s.ReferenceSource(ctx, src)
	if err != nil || state.LatestID == "" || state.ParserVersion != 1 {
		t.Fatalf("candidate missing: %+v %v", state, err)
	}
	if err := s.VerifyReferenceVersion(ctx, actor, state.LatestID, strings.Repeat("b", 64), "wrong version", now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong digest accepted: %v", err)
	}
	if err := s.VerifyReferenceVersion(ctx, actor, state.LatestID, digest, "stale source", now.Add(time.Second)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale source accepted: %v", err)
	}
	if err := s.VerifyReferenceVersion(ctx, actor, state.LatestID, digest, "source checked", now); err != nil {
		t.Fatal(err)
	}
	versions, err := s.ReferenceVersions(ctx, src)
	if err != nil || len(versions) != 1 || versions[0].ReviewReason != "source checked" {
		t.Fatalf("review missing: %+v %v", versions, err)
	}
	src = domain.PriceSourceLiteLLM
	_, thirdParty, err := s.ClaimReferenceSource(ctx, src, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteReferenceSource(ctx, src, thirdParty, now, now.Add(time.Hour), check); err != nil {
		t.Fatal(err)
	}
	state, err = s.ReferenceSource(ctx, src)
	if err != nil || state.LatestID == "" {
		t.Fatal(state, err)
	}
	if err := s.VerifyReferenceVersion(ctx, actor, state.LatestID, digest, "third-party finding", now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("third-party discovery was promoted: %v", err)
	}
}
