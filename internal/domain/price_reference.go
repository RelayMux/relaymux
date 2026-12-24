package domain

const (
	PriceSourceOpenAIStandard = "openai-standard"
	PriceSourceLiteLLM        = "litellm-discovery"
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
	ReviewReason  string `json:"review_reason,omitempty"`
}

type ReferenceSourceState struct {
	ID            string `json:"id"`
	Enabled       bool   `json:"enabled"`
	LastCheck     int64  `json:"last_check,omitempty"`
	LastSuccess   int64  `json:"last_success,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	LatestID      string `json:"latest_id,omitempty"`
	PreviousID    string `json:"previous_id,omitempty"`
	ETag          string `json:"-"`
	LastModified  string `json:"-"`
	ParserVersion int    `json:"-"`
}
