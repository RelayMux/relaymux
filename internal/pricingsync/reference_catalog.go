package pricingsync

import (
	"cmp"
	"context"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

var (
	dateSuffixPattern = regexp.MustCompile(`(?:-latest|-preview|-\d{4}-\d{2}-\d{2}|-\d{8})$`)

	directVendors = map[string]bool{
		"openai":    true,
		"anthropic": true,
		"google":    true,
		"gemini":    true,
		"deepseek":  true,
		"xai":       true,
		"mistral":   true,
	}

	resellerPrefixes = []string{
		"openrouter/",
		"bedrock_converse/",
		"bedrock/",
		"vertex_ai/",
		"azure_ai/",
		"azure/",
		"together_ai/",
		"fireworks_ai/",
		"deepinfra/",
		"sagemaker/",
		"replicate/",
		"databricks/",
		"snowflake/",
		"cloudflare/",
		"github_copilot/",
		"github/",
	}

	resellerVendors = map[string]bool{
		"openrouter":                 true,
		"bedrock":                    true,
		"bedrock_converse":           true,
		"vertex_ai":                  true,
		"vertex_ai-language-models":  true,
		"vertex_ai-anthropic_models": true,
		"azure":                      true,
		"azure_ai":                   true,
		"together_ai":                true,
		"fireworks_ai":               true,
		"deepinfra":                  true,
		"replicate":                  true,
		"perplexity":                 true,
		"groq":                       true,
		"aws":                        true,
		"cloudflare":                 true,
		"github":                     true,
		"github_copilot":             true,
		"sagemaker":                  true,
		"databricks":                 true,
		"snowflake":                  true,
	}

	knownDirectPrefixes = []string{
		"openai/",
		"anthropic/",
		"google/",
		"gemini/",
		"deepseek/",
		"xai/",
		"mistral/",
	}
)

// ResolveUnifiedCatalog loads active official and LiteLLM reference snapshots
// from Store and merges them with BuiltinFallbackModels using strict priority:
// openai-standard (official) > litellm-discovery (litellm) > builtin-fallback.
func ResolveUnifiedCatalog(ctx context.Context, st *store.Store) ([]domain.UnifiedReferenceModel, error) {
	officialVerID, officialRows, err := loadActiveSourcePrices(ctx, st, domain.PriceSourceOpenAIStandard)
	if err != nil {
		return nil, err
	}
	litellmVerID, litellmRows, err := loadActiveSourcePrices(ctx, st, domain.PriceSourceLiteLLM)
	if err != nil {
		return nil, err
	}
	return MergeUnifiedCatalog(officialVerID, officialRows, litellmVerID, litellmRows, BuiltinFallbackSnapshot()), nil
}

func loadActiveSourcePrices(ctx context.Context, st *store.Store, sourceID string) (string, []domain.ReferencePrice, error) {
	state, err := st.ReferenceSource(ctx, sourceID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", nil, nil
		}
		return "", nil, err
	}
	if state.ActiveVersionID == "" {
		return "", nil, nil
	}
	ver, rows, err := st.ReferenceVersion(ctx, state.ActiveVersionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", nil, nil
		}
		return "", nil, err
	}
	return ver.ID, rows, nil
}

// MergeUnifiedCatalog aggregates per-meter reference prices into 1-row-per-model
// records and merges them in priority order: official > litellm > fallback.
func MergeUnifiedCatalog(
	officialVerID string,
	official []domain.ReferencePrice,
	litellmVerID string,
	litellm []domain.ReferencePrice,
	fallback []domain.UnifiedReferenceModel,
) []domain.UnifiedReferenceModel {
	merged := make(map[string]domain.UnifiedReferenceModel, len(fallback)+64)

	for _, m := range fallback {
		key := strings.ToLower(strings.TrimSpace(m.ReferenceModel))
		if key == "" {
			continue
		}
		m.Vendor = canonicalVendor(m.Vendor)
		if m.SourceID == "" {
			m.SourceID = domain.PriceSourceBuiltinFallback
		}
		if m.SourceLabel == "" {
			m.SourceLabel = "fallback"
		}
		if m.Currency == "" {
			m.Currency = domain.USD
		}
		merged[key] = m
	}

	for _, m := range aggregateLiteLLMModels(litellmVerID, litellm) {
		key := strings.ToLower(strings.TrimSpace(m.ReferenceModel))
		if key != "" {
			merged[key] = m
		}
	}

	for _, m := range aggregateOfficialModels(officialVerID, official) {
		key := strings.ToLower(strings.TrimSpace(m.ReferenceModel))
		if key != "" {
			merged[key] = m
		}
	}

	out := make([]domain.UnifiedReferenceModel, 0, len(merged))
	for _, m := range merged {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b domain.UnifiedReferenceModel) int {
		return cmp.Or(cmp.Compare(a.Vendor, b.Vendor), cmp.Compare(a.ReferenceModel, b.ReferenceModel))
	})
	return out
}

type aggregatedModelCandidate struct {
	model         domain.UnifiedReferenceModel
	rawID         string
	rawVendor     string
	vendorRank    int
	pricedMeters  int
	hasInput      bool
	hasOutput     bool
	hasCacheRead  bool
	hasCacheWrite bool
	writeRet      int64
}

func aggregateOfficialModels(versionID string, rows []domain.ReferencePrice) []domain.UnifiedReferenceModel {
	byModel := make(map[string]*aggregatedModelCandidate)
	for _, row := range rows {
		if row.State != "priced" || (row.Currency != "" && row.Currency != domain.USD) {
			continue
		}
		if row.Context != "" && row.Context != "short" {
			continue
		}
		micro, ok := priceToMicroPer1M(row)
		if !ok {
			continue
		}
		id := strings.TrimSpace(row.Model)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		c := byModel[key]
		if c == nil {
			c = &aggregatedModelCandidate{
				model: domain.UnifiedReferenceModel{
					ReferenceModel: id,
					Vendor:         canonicalVendor(row.Vendor),
					SourceID:       domain.PriceSourceOpenAIStandard,
					SourceLabel:    "official",
					VersionID:      versionID,
					Currency:       domain.USD,
				},
				rawID:     id,
				rawVendor: row.Vendor,
			}
			byModel[key] = c
		}
		applyMeterToCandidate(c, row.Meter, row.Retention, micro)
	}
	out := make([]domain.UnifiedReferenceModel, 0, len(byModel))
	for _, c := range byModel {
		if c.hasInput || c.hasOutput {
			out = append(out, c.model)
		}
	}
	return out
}

func aggregateLiteLLMModels(versionID string, rows []domain.ReferencePrice) []domain.UnifiedReferenceModel {
	type groupKey struct {
		vendor string
		model  string
	}
	grouped := make(map[groupKey]*aggregatedModelCandidate)
	for _, row := range rows {
		if row.State != "priced" || (row.Currency != "" && row.Currency != domain.USD) {
			continue
		}
		micro, ok := priceToMicroPer1M(row)
		if !ok {
			continue
		}
		gk := groupKey{vendor: row.Vendor, model: row.Model}
		c := grouped[gk]
		if c == nil {
			canonID := canonicalCatalogModelName(row.Vendor, row.Model)
			c = &aggregatedModelCandidate{
				model: domain.UnifiedReferenceModel{
					ReferenceModel: canonID,
					Vendor:         canonicalVendor(row.Vendor),
					SourceID:       domain.PriceSourceLiteLLM,
					SourceLabel:    "litellm",
					VersionID:      versionID,
					Currency:       domain.USD,
				},
				rawID:      row.Model,
				rawVendor:  row.Vendor,
				vendorRank: vendorPriorityRank(row.Vendor),
			}
			grouped[gk] = c
		}
		applyMeterToCandidate(c, row.Meter, row.Retention, micro)
	}

	best := make(map[string]*aggregatedModelCandidate, len(grouped))
	for _, c := range grouped {
		if !c.hasInput && !c.hasOutput {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(c.model.ReferenceModel))
		if key == "" {
			continue
		}
		prev := best[key]
		if prev == nil || isBetterCandidate(c, prev) {
			best[key] = c
		}
	}
	out := make([]domain.UnifiedReferenceModel, 0, len(best))
	for _, c := range best {
		out = append(out, c.model)
	}
	return out
}

func applyMeterToCandidate(c *aggregatedModelCandidate, meter string, retention, micro int64) {
	switch meter {
	case "input_tokens":
		c.model.InputMicroPer1M = micro
		if !c.hasInput {
			c.hasInput = true
			c.pricedMeters++
		}
	case "output_tokens":
		c.model.OutputMicroPer1M = micro
		if !c.hasOutput {
			c.hasOutput = true
			c.pricedMeters++
		}
	case "cache_read_tokens":
		c.model.CacheReadMicroPer1M = micro
		if !c.hasCacheRead {
			c.hasCacheRead = true
			c.pricedMeters++
		}
	case "cache_write_tokens":
		if !c.hasCacheWrite || retention == 0 || (c.writeRet > 0 && retention > 0 && retention < c.writeRet) {
			c.model.CacheWriteMicroPer1M = micro
			c.writeRet = retention
		}
		if !c.hasCacheWrite {
			c.hasCacheWrite = true
			c.pricedMeters++
		}
	}
}

func isBetterCandidate(a, b *aggregatedModelCandidate) bool {
	if a.vendorRank != b.vendorRank {
		return a.vendorRank < b.vendorRank
	}
	if a.pricedMeters != b.pricedMeters {
		return a.pricedMeters > b.pricedMeters
	}
	if len(a.rawID) != len(b.rawID) {
		return len(a.rawID) < len(b.rawID)
	}
	return a.rawID < b.rawID
}

func vendorPriorityRank(vendor string) int {
	v := strings.ToLower(strings.TrimSpace(vendor))
	if directVendors[v] {
		return 1
	}
	if resellerVendors[v] {
		return 3
	}
	return 2
}

func canonicalVendor(vendor string) string {
	v := strings.ToLower(strings.TrimSpace(vendor))
	if v == "gemini" {
		return "google"
	}
	return v
}

func canonicalCatalogModelName(vendor, rawID string) string {
	id := strings.TrimSpace(rawID)
	lower := strings.ToLower(id)
	for _, pfx := range resellerPrefixes {
		if strings.HasPrefix(lower, pfx) {
			id = id[len(pfx):]
			lower = strings.ToLower(id)
			break
		}
	}
	if v := strings.ToLower(strings.TrimSpace(vendor)); v != "" && strings.HasPrefix(lower, v+"/") {
		id = id[len(v)+1:]
		lower = strings.ToLower(id)
	}
	for _, pfx := range knownDirectPrefixes {
		if strings.HasPrefix(lower, pfx) {
			id = id[len(pfx):]
			break
		}
	}
	return strings.TrimSpace(id)
}

func priceToMicroPer1M(p domain.ReferencePrice) (int64, bool) {
	if p.State != "priced" || p.Basis <= 0 || p.PriceMicro < 0 {
		return 0, false
	}
	r := big.NewRat(p.PriceMicro, p.Basis)
	r.Mul(r, big.NewRat(domain.TokensPer1M, 1))
	v, err := ceilRatInt64(r)
	if err != nil {
		return 0, false
	}
	return v, true
}

// MatchReferenceModel recommends the best matching unified reference model for
// a site model ID using exact match, vendor-prefix stripping, dot/dash
// normalization, and date/preview suffix normalization.
func MatchReferenceModel(siteModelID string, catalog []domain.UnifiedReferenceModel) (domain.UnifiedReferenceModel, bool) {
	rawTarget := strings.ToLower(strings.TrimSpace(siteModelID))
	if rawTarget == "" || len(catalog) == 0 {
		return domain.UnifiedReferenceModel{}, false
	}
	noPrefix := stripModelVendorPrefix(rawTarget)
	normTarget := normalizeDotDash(noPrefix)
	baseTarget := stripDateSuffix(normTarget)

	bestIdx := -1
	bestTier := 99
	for i := range catalog {
		candRaw := strings.ToLower(strings.TrimSpace(catalog[i].ReferenceModel))
		if candRaw == "" {
			continue
		}
		candNoPrefix := stripModelVendorPrefix(candRaw)
		candNorm := normalizeDotDash(candNoPrefix)
		candBase := stripDateSuffix(candNorm)

		tier := 99
		switch {
		case candRaw == rawTarget:
			tier = 1
		case candNoPrefix == noPrefix:
			tier = 2
		case candNorm == normTarget:
			tier = 3
		case baseTarget != "" && candBase == baseTarget:
			tier = 4
		}
		if tier == 99 {
			continue
		}
		if bestIdx == -1 || isBetterMatch(tier, catalog[i], bestTier, catalog[bestIdx]) {
			bestIdx = i
			bestTier = tier
		}
	}
	if bestIdx == -1 {
		return domain.UnifiedReferenceModel{}, false
	}
	return catalog[bestIdx], true
}

func isBetterMatch(tierA int, a domain.UnifiedReferenceModel, tierB int, b domain.UnifiedReferenceModel) bool {
	if tierA != tierB {
		return tierA < tierB
	}
	rankA, rankB := sourceLabelRank(a.SourceLabel), sourceLabelRank(b.SourceLabel)
	if rankA != rankB {
		return rankA < rankB
	}
	if len(a.ReferenceModel) != len(b.ReferenceModel) {
		return len(a.ReferenceModel) > len(b.ReferenceModel)
	}
	return a.ReferenceModel < b.ReferenceModel
}

func sourceLabelRank(label string) int {
	switch label {
	case "official":
		return 1
	case "litellm":
		return 2
	default:
		return 3
	}
}

func stripModelVendorPrefix(s string) string {
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}

func normalizeDotDash(s string) string {
	return strings.ReplaceAll(s, ".", "-")
}

func stripDateSuffix(s string) string {
	return dateSuffixPattern.ReplaceAllString(s, "")
}

// SearchReferenceCatalog filters unified reference models by query and vendor
// with deterministic pagination. Returns the page slice and total match count.
func SearchReferenceCatalog(catalog []domain.UnifiedReferenceModel, query, vendor string, offset, limit int) ([]domain.UnifiedReferenceModel, int) {
	q := strings.ToLower(strings.TrimSpace(query))
	v := canonicalVendor(vendor)
	filtered := make([]domain.UnifiedReferenceModel, 0, len(catalog))
	for _, m := range catalog {
		if v != "" && canonicalVendor(m.Vendor) != v {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(m.ReferenceModel), q) &&
			!strings.Contains(strings.ToLower(m.Vendor), q) &&
			!strings.Contains(strings.ToLower(m.SourceLabel), q) {
			continue
		}
		filtered = append(filtered, m)
	}
	total := len(filtered)
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	return filtered[offset:end], total
}
