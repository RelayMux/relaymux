package domain

const (
	PriceSourceOpenAIStandard  = "openai-standard"
	PriceSourceLiteLLM         = "litellm-discovery"
	PriceSourceBuiltinFallback = "builtin-fallback"

	ReferencePricingModeFixed  = "fixed"
	ReferencePricingModeFollow = "follow_reference"

	BreakerStatusNormal  = "normal"
	BreakerStatusTripped = "tripped"

	DefaultMultiplierPPM int64 = 1_000_000
)

// ReferenceKey identifies a source's billing dimensions. The model is the
// published billing ID. A gateway model name or provider alias is separate.
type ReferenceKey struct {
	Vendor       string   `json:"vendor"`
	Model        string   `json:"model"`
	Region       string   `json:"region,omitempty"`
	ServiceTier  string   `json:"service_tier,omitempty"`
	Modality     string   `json:"modality"`
	Context      string   `json:"context,omitempty"`
	ContextLimit int64    `json:"context_limit,omitempty"`
	Meter        string   `json:"meter"`
	Retention    int64    `json:"retention_minutes,omitempty"`
	Unit         string   `json:"unit"`
	Currency     Currency `json:"currency"`
}

type ReferencePrice struct {
	ReferenceKey
	SourceLabel string `json:"source_label,omitempty"`
	Raw         string `json:"raw,omitempty"`
	State       string `json:"state"`
	PriceMicro  int64  `json:"price_micro,string"`
	Basis       int64  `json:"basis,string"`
}

type ReferenceVersion struct {
	ID            string `json:"id"`
	SourceID      string `json:"source_id"`
	Digest        string `json:"digest"`
	SourceDigest  string `json:"source_digest"`
	ParserVersion int    `json:"parser_version"`
	ObservedAt    int64  `json:"observed_at"`
	EntryCount    int    `json:"entry_count"`
	PreviousID    string `json:"previous_id,omitempty"`
	ReviewedAt    int64  `json:"reviewed_at,omitempty"`
	EffectiveAt   int64  `json:"effective_at,omitempty"`
	ReviewReason  string `json:"review_reason,omitempty"`
}

type ReferenceBreakerAlert struct {
	Kind      string `json:"kind"`
	Model     string `json:"model,omitempty"`
	Meter     string `json:"meter,omitempty"`
	Previous  string `json:"previous,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Message   string `json:"message"`
}

type ReferenceSourceState struct {
	ID               string                  `json:"id"`
	Enabled          bool                    `json:"enabled"`
	LastCheck        int64                   `json:"last_check,omitempty"`
	LastSuccess      int64                   `json:"last_success,omitempty"`
	LastError        string                  `json:"last_error,omitempty"`
	LatestID         string                  `json:"latest_id,omitempty"`
	PreviousID       string                  `json:"previous_id,omitempty"`
	ActiveVersionID  string                  `json:"active_version_id,omitempty"`
	PendingVersionID string                  `json:"pending_version_id,omitempty"`
	BreakerStatus    string                  `json:"breaker_status"`
	BreakerReason    string                  `json:"breaker_reason,omitempty"`
	BreakerAlerts    []ReferenceBreakerAlert `json:"breaker_alerts,omitempty"`
	ETag             string                  `json:"-"`
	LastModified     string                  `json:"-"`
	ParserVersion    int                     `json:"-"`
}

type UnifiedReferenceModel struct {
	ReferenceModel       string   `json:"reference_model"`
	Vendor               string   `json:"vendor"`
	SourceID             string   `json:"source_id"`
	SourceLabel          string   `json:"source_label"`
	VersionID            string   `json:"version_id,omitempty"`
	InputMicroPer1M      int64    `json:"input_micro_per_1m"`
	OutputMicroPer1M     int64    `json:"output_micro_per_1m"`
	CacheReadMicroPer1M  int64    `json:"cache_read_micro_per_1m"`
	CacheWriteMicroPer1M int64    `json:"cache_write_micro_per_1m"`
	Currency             Currency `json:"currency"`
}

type ModelReferencePricing struct {
	ModelID           string `json:"model_id"`
	PricingMode       string `json:"pricing_mode"`
	ReferenceModel    string `json:"reference_model,omitempty"`
	ReferenceSource   string `json:"reference_source,omitempty"`
	MultiplierPPM     int64  `json:"multiplier_ppm"`
	ResolvedSource    string `json:"resolved_source,omitempty"`
	ResolvedVersionID string `json:"resolved_version_id,omitempty"`
	LastSyncedAt      int64  `json:"last_synced_at,omitempty"`
	UpdatedAt         int64  `json:"updated_at,omitempty"`
}

// ReferenceSelector identifies the billing schedule before its meter, context,
// specification and retention rows are chosen. All fields match literally.
type ReferenceSelector struct {
	Vendor      string   `json:"vendor"`
	Model       string   `json:"model"`
	Region      string   `json:"region"`
	ServiceTier string   `json:"service_tier"`
	Modality    string   `json:"modality"`
	Currency    Currency `json:"currency"`
}

func (k ReferenceKey) Selector() ReferenceSelector {
	return ReferenceSelector{k.Vendor, k.Model, k.Region, k.ServiceTier, k.Modality, k.Currency}
}

type ReferencePurpose string

const (
	ReferenceProcurement ReferencePurpose = "procurement"
	ReferenceRetail      ReferencePurpose = "retail"
)

type ReferencePublication struct {
	Purpose        ReferencePurpose  `json:"purpose"`
	TargetID       string            `json:"target_id"`
	TargetRevision int64             `json:"target_revision"`
	PreviousID     string            `json:"previous_id"`
	VersionID      string            `json:"version_id"`
	Selector       ReferenceSelector `json:"selector"`
	Locked         bool              `json:"locked"`
	FollowOfficial bool              `json:"follow_official,omitempty"`
	Unlock         bool              `json:"unlock,omitempty"`
	RestoreID      string            `json:"restore_batch_id,omitempty"`
}

type ReferenceBatch struct {
	ID          string                 `json:"id"`
	Reason      string                 `json:"reason"`
	EffectiveAt int64                  `json:"effective_at"`
	PublishedAt int64                  `json:"published_at,omitempty"`
	Failure     string                 `json:"failure,omitempty"`
	Items       []ReferencePublication `json:"items"`
}

type ActiveReference struct {
	BatchID string `json:"batch_id"`
	ReferencePublication
}
