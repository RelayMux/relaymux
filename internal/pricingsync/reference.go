package pricingsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

const ReferenceMaxAge = 48 * time.Hour

const referenceInterval = 6 * time.Hour

type ReferenceSource struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Official bool   `json:"official"`
	accept   string
	version  int
	parse    func([]byte) ([]domain.ReferencePrice, error)
}

var referenceSources = []ReferenceSource{
	{domain.PriceSourceOpenAIStandard, "https://developers.openai.com/api/docs/pricing.md", true, "text/markdown", 1, parseOpenAIStandard},
	{domain.PriceSourceLiteLLM, "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json", false, "application/json", 1, parseLiteLLMDiscovery},
}

func ReferenceSources() []ReferenceSource { return slices.Clone(referenceSources) }

func FindReferenceSource(id string) (ReferenceSource, error) {
	for _, src := range referenceSources {
		if src.ID == id {
			return src, nil
		}
	}
	return ReferenceSource{}, domain.ErrNotFound
}

type referenceHTTP interface {
	Do(*http.Request, egress.RequestOptions) (*http.Response, error)
}

// ReferenceIncreaseObserver receives an official source ID once a new
// candidate with a price increase is stored.
type ReferenceIncreaseObserver func(context.Context, string)

func (s *Service) RefreshReference(ctx context.Context, id string, logger *slog.Logger, observe ReferenceIncreaseObserver) error {
	src, err := FindReferenceSource(id)
	if err != nil {
		return err
	}
	err = s.refreshReference(ctx, s.egress, src, true, logger, observe)
	if errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("%w: pricing source refresh already running", domain.ErrConflict)
	}
	return err
}

func (s *Service) RunReferences(ctx context.Context, logger *slog.Logger, observe ReferenceIncreaseObserver) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			for _, src := range referenceSources {
				err := s.refreshReference(ctx, s.egress, src, false, logger, observe)
				if err != nil && !errors.Is(err, domain.ErrNotFound) && ctx.Err() == nil {
					logger.Warn("price reference refresh failed", "source", src.ID, "error", err)
				}
			}
			timer.Reset(time.Minute)
		}
	}
}

func (s *Service) refreshReference(ctx context.Context, client referenceHTTP, src ReferenceSource, manual bool, logger *slog.Logger, observe ReferenceIncreaseObserver) error {
	state, token, err := s.store.ClaimReferenceSource(ctx, src.ID, time.Now().UTC(), 90*time.Second, manual)
	if err != nil {
		return err
	}
	check, fetchErr := fetchReference(ctx, client, src, state)
	now := time.Now().UTC()
	if fetchErr != nil {
		check.Failure = fetchErr.Error()
	}
	var change ReferenceSummary
	if len(check.Prices) > 0 && state.LatestID != "" {
		_, previous, err := s.store.ReferenceVersion(ctx, state.LatestID)
		if err != nil {
			return err
		}
		_, change = CompareReferences(previous, check.Prices)
	}
	// Complete the lease even when the browser disconnects during the fetch.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.CompleteReferenceSource(saveCtx, src.ID, token, now, now.Add(referenceInterval), check); err != nil {
		return errors.Join(fetchErr, err)
	}
	if (src.Official && change.Raised > 0) || change.Removed > 0 || change.CoverageChanged {
		logger.Warn("price reference changes need review", "source", src.ID, "digest", check.Version.Digest,
			"raised", change.Raised, "removed", change.Removed, "coverage_changed", change.CoverageChanged)
	}
	if src.Official && change.Raised > 0 && observe != nil {
		observe(saveCtx, src.ID)
	}
	return fetchErr
}

func fetchReference(ctx context.Context, client referenceHTTP, src ReferenceSource, state domain.ReferenceSourceState) (store.ReferenceCheck, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check, retry, err := fetchReferenceOnce(ctx, client, src, state)
	if !retry || ctx.Err() != nil {
		return check, err
	}
	select {
	case <-ctx.Done():
		return store.ReferenceCheck{}, ctx.Err()
	case <-time.After(500 * time.Millisecond):
	}
	check, _, err = fetchReferenceOnce(ctx, client, src, state)
	return check, err
}

func fetchReferenceOnce(ctx context.Context, client referenceHTTP, src ReferenceSource, state domain.ReferenceSourceState) (store.ReferenceCheck, bool, error) {
	var check store.ReferenceCheck
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return check, false, err
	}
	req.Header.Set("Accept", src.accept)
	req.Header.Set("User-Agent", "RelayMux pricing reference sync")
	conditional := state.LatestID != "" && state.ParserVersion == src.version
	if conditional && state.ETag != "" {
		req.Header.Set("If-None-Match", state.ETag)
	}
	if conditional && state.LastModified != "" {
		req.Header.Set("If-Modified-Since", state.LastModified)
	}
	resp, err := client.Do(req, egress.RequestOptions{Mode: domain.EgressDirect, NoRedirect: true})
	if err != nil {
		return check, true, fmt.Errorf("%w: reference feed request failed: %v", domain.ErrUpstreamUnavailable, err)
	}
	defer resp.Body.Close()
	check.Version.ParserVersion = src.version
	if resp.StatusCode == http.StatusNotModified && conditional && (state.ETag != "" || state.LastModified != "") {
		check.ETag, check.LastModified = state.ETag, state.LastModified
		return check, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		retry := resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout
		return check, retry, fmt.Errorf("%w: reference feed HTTP %d", domain.ErrUpstreamUnavailable, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPricingFeedBytes+1))
	if err != nil {
		return check, true, fmt.Errorf("%w: incomplete reference feed", domain.ErrUpstreamUnavailable)
	}
	if len(raw) > maxPricingFeedBytes {
		return check, false, fmt.Errorf("%w: reference feed exceeds size limit", domain.ErrUpstreamUnavailable)
	}
	prices, err := src.parse(raw)
	if err != nil {
		return check, false, fmt.Errorf("%w: %v", domain.ErrUpstreamUnavailable, err)
	}
	if err := sortReferencePrices(prices); err != nil {
		return check, false, err
	}
	normalized, err := json.Marshal(prices)
	if err != nil {
		return check, false, err
	}
	check.Prices = prices
	check.Version.Digest = referenceHash(normalized)
	check.Version.SourceDigest = referenceHash(raw)
	check.ETag = referenceValidator(resp.Header.Get("ETag"))
	if _, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		check.LastModified = resp.Header.Get("Last-Modified")
	}
	return check, false, nil
}

func referenceValidator(v string) string {
	if len(v) > 256 || strings.ContainsAny(v, "\r\n\t") {
		return ""
	}
	return v
}

func referenceHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
