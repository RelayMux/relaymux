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
	Bindable bool   `json:"bindable"`
	accept   string
	version  int
	parse    func([]byte) ([]domain.ReferencePrice, error)
}

var referenceSources = []ReferenceSource{
	{domain.PriceSourceOpenAIStandard, "https://developers.openai.com/api/docs/pricing.md", true, true, "text/markdown", 1, parseOpenAIStandard},
	{domain.PriceSourceLiteLLM, "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json", false, true, "application/json", 1, parseLiteLLMDiscovery},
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

// ReferenceActiveObserver receives a source ID and version ID when a new
// reference version passes guardrails and becomes active.
type ReferenceActiveObserver func(ctx context.Context, sourceID, versionID string)

// ReferenceRefreshResult describes the outcome of refreshing one reference source.
type ReferenceRefreshResult struct {
	SourceID       string                         `json:"source_id"`
	Status         string                         `json:"status"`
	ActiveID       string                         `json:"active_version_id,omitempty"`
	PendingID      string                         `json:"pending_version_id,omitempty"`
	Summary        ReferenceSummary               `json:"summary"`
	BreakerTripped bool                           `json:"breaker_tripped,omitempty"`
	BreakerReason  string                         `json:"breaker_reason,omitempty"`
	BreakerAlerts  []domain.ReferenceBreakerAlert `json:"breaker_alerts,omitempty"`
	Error          string                         `json:"error,omitempty"`
}

func (s *Service) RefreshReference(ctx context.Context, id string, logger *slog.Logger, observe ReferenceIncreaseObserver) error {
	_, err := s.RefreshReferenceDetailed(ctx, id, logger, observe, nil)
	return err
}

func (s *Service) RefreshReferenceDetailed(ctx context.Context, id string, logger *slog.Logger, observe ReferenceIncreaseObserver, onActive ReferenceActiveObserver) (ReferenceRefreshResult, error) {
	src, err := FindReferenceSource(id)
	if err != nil {
		return ReferenceRefreshResult{SourceID: id, Status: "failed", Error: err.Error()}, err
	}
	res, err := s.refreshReferenceDetailed(ctx, s.egress, src, true, logger, observe, onActive)
	if errors.Is(err, domain.ErrNotFound) {
		return res, fmt.Errorf("%w: pricing source refresh already running", domain.ErrConflict)
	}
	return res, err
}

func (s *Service) RefreshAllReferences(ctx context.Context, logger *slog.Logger, observe ReferenceIncreaseObserver, onActive ReferenceActiveObserver) ([]ReferenceRefreshResult, error) {
	results := make([]ReferenceRefreshResult, 0, len(referenceSources))
	var errs []error
	for _, src := range referenceSources {
		res, err := s.refreshReferenceDetailed(ctx, s.egress, src, true, logger, observe, onActive)
		if errors.Is(err, domain.ErrNotFound) {
			err = fmt.Errorf("%w: pricing source refresh already running", domain.ErrConflict)
		}
		results = append(results, res)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", src.ID, err))
		}
	}
	return results, errors.Join(errs...)
}

func (s *Service) RunReferences(ctx context.Context, logger *slog.Logger, observe ReferenceIncreaseObserver, onActive ...ReferenceActiveObserver) {
	var activeObs ReferenceActiveObserver
	for _, fn := range onActive {
		if fn != nil {
			activeObs = fn
			break
		}
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			for _, src := range referenceSources {
				_, err := s.refreshReferenceDetailed(ctx, s.egress, src, false, logger, observe, activeObs)
				if err != nil && !errors.Is(err, domain.ErrNotFound) && ctx.Err() == nil {
					logger.Warn("price reference refresh failed", "source", src.ID, "error", err)
				}
			}
			timer.Reset(time.Minute)
		}
	}
}

func (s *Service) refreshReference(ctx context.Context, client referenceHTTP, src ReferenceSource, manual bool, logger *slog.Logger, observe ReferenceIncreaseObserver) error {
	_, err := s.refreshReferenceDetailed(ctx, client, src, manual, logger, observe, nil)
	return err
}

func (s *Service) refreshReferenceDetailed(ctx context.Context, client referenceHTTP, src ReferenceSource, manual bool, logger *slog.Logger, observe ReferenceIncreaseObserver, onActive ReferenceActiveObserver) (ReferenceRefreshResult, error) {
	res := ReferenceRefreshResult{SourceID: src.ID}
	state, token, err := s.store.ClaimReferenceSource(ctx, src.ID, time.Now().UTC(), 90*time.Second, manual)
	if err != nil {
		res.Status = "failed"
		res.Error = err.Error()
		return res, err
	}
	res.ActiveID = state.ActiveVersionID
	res.PendingID = state.PendingVersionID
	baselineID := state.ActiveVersionID
	if baselineID == "" {
		baselineID = state.LatestID
	}

	check, fetchErr := fetchReference(ctx, client, src, state)
	now := time.Now().UTC()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	completeFailure := func(cause error) (ReferenceRefreshResult, error) {
		check.Failure = cause.Error()
		check.Prices = nil
		res.Status = "failed"
		res.Error = cause.Error()
		if err := s.store.CompleteReferenceSource(saveCtx, src.ID, token, now, now.Add(referenceInterval), check); err != nil {
			return res, errors.Join(cause, err)
		}
		return res, cause
	}

	if fetchErr != nil {
		return completeFailure(fetchErr)
	}

	// HTTP 304 Not Modified: keep active version and skip recalculation.
	if len(check.Prices) == 0 {
		if err := s.store.CompleteReferenceSource(saveCtx, src.ID, token, now, now.Add(referenceInterval), check); err != nil {
			return res, err
		}
		res.Status = "unchanged"
		return res, nil
	}

	var (
		baseVer  domain.ReferenceVersion
		previous []domain.ReferencePrice
	)
	if baselineID != "" {
		baseVer, previous, err = s.store.ReferenceVersion(ctx, baselineID)
		if err != nil {
			return completeFailure(err)
		}
		// Identical normalized content digest against active version: skip recalculation.
		if state.ActiveVersionID != "" &&
			state.BreakerStatus != domain.BreakerStatusTripped &&
			baseVer.Digest == check.Version.Digest &&
			baseVer.ParserVersion == check.Version.ParserVersion {
			check.Prices = nil
			if err := s.store.CompleteReferenceSource(saveCtx, src.ID, token, now, now.Add(referenceInterval), check); err != nil {
				return res, err
			}
			res.Status = "unchanged"
			return res, nil
		}
	}

	var change ReferenceSummary
	if len(previous) > 0 {
		_, change = CompareReferences(previous, check.Prices)
	}
	res.Summary = change

	bindings, err := s.store.ListModelReferencePricing(ctx)
	if err != nil {
		return completeFailure(err)
	}
	boundModels := make(map[string]bool)
	for _, b := range bindings {
		if b.PricingMode == domain.ReferencePricingModeFollow {
			if lower := strings.ToLower(strings.TrimSpace(b.ReferenceModel)); lower != "" {
				boundModels[lower] = true
				if bare := stripModelVendorPrefix(lower); bare != "" {
					boundModels[bare] = true
				}
			}
		}
	}

	guard := EvaluateReferenceGuardrails(previous, check.Prices, boundModels)
	check.BreakerTripped = guard.Tripped
	check.BreakerReason = guard.Reason
	check.BreakerAlerts = guard.Alerts

	// Complete the lease even when the browser disconnects during the fetch.
	if err := s.store.CompleteReferenceSource(saveCtx, src.ID, token, now, now.Add(referenceInterval), check); err != nil {
		return res, err
	}
	updatedState, stateErr := s.store.ReferenceSource(saveCtx, src.ID)
	if stateErr == nil {
		res.ActiveID = updatedState.ActiveVersionID
		res.PendingID = updatedState.PendingVersionID
	}

	if guard.Tripped {
		res.Status = "tripped"
		res.BreakerTripped = true
		res.BreakerReason = guard.Reason
		res.BreakerAlerts = guard.Alerts
		logger.Warn("price reference breaker tripped", "source", src.ID, "digest", check.Version.Digest,
			"reason", guard.Reason, "alerts", len(guard.Alerts))
		if src.Official && change.Raised > 0 && observe != nil {
			observe(saveCtx, src.ID)
		}
		return res, nil
	}

	if (src.Official && change.Raised > 0) || change.Removed > 0 || change.CoverageChanged {
		logger.Warn("price reference changes need review", "source", src.ID, "digest", check.Version.Digest,
			"raised", change.Raised, "removed", change.Removed, "coverage_changed", change.CoverageChanged)
	}
	if src.Official && change.Raised > 0 && observe != nil {
		observe(saveCtx, src.ID)
	}
	if stateErr == nil && updatedState.ActiveVersionID == state.ActiveVersionID {
		res.Status = "unchanged"
		return res, nil
	}
	res.Status = "applied"
	if onActive != nil && res.ActiveID != "" {
		onActive(saveCtx, src.ID, res.ActiveID)
	}
	return res, nil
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
