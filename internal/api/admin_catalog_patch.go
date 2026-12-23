package api

import "github.com/RelayMux/relaymux/internal/domain"

// modelUpsertRequest mirrors domain.Model with pointer fields for columns whose zero value
// is a meaningful stored value, so partial updates can preserve omitted fields.
type modelUpsertRequest struct {
	ID                   string                 `json:"id"`
	DisplayName          string                 `json:"display_name"`
	Modality             domain.Modality        `json:"modality"`
	AccessMode           domain.AccessMode      `json:"access_mode"`
	RoutingStrategy      domain.RoutingStrategy `json:"routing_strategy"`
	StickyEnabled        *bool                  `json:"sticky_enabled"`
	StickyTTLSec         *int                   `json:"sticky_ttl_sec"`
	BillingMode          domain.BillingMode     `json:"billing_mode"`
	InputMicroPer1M      int64                  `json:"input_micro_per_1m"`
	OutputMicroPer1M     int64                  `json:"output_micro_per_1m"`
	CacheReadMicroPer1M  int64                  `json:"cache_read_micro_per_1m"`
	CacheWriteMicroPer1M int64                  `json:"cache_write_micro_per_1m"`
	FixedMicro           int64                  `json:"fixed_micro"`
	MinHoldMicro         *int64                 `json:"min_hold_micro"`
	RetailRevision       int64                  `json:"retail_revision"`
	RetailSpecJSON       *string                `json:"retail_spec_json"`
	CapabilitiesJSON     *string                `json:"capabilities_json"`
	VisibleInStorefront  *bool                  `json:"visible_in_storefront"`
	Enabled              *bool                  `json:"enabled"`
	SortOrder            *int                   `json:"sort_order"`
}

func (req modelUpsertRequest) toDomain(existing *domain.Model) domain.Model {
	m := domain.Model{
		ID:                   req.ID,
		DisplayName:          req.DisplayName,
		Modality:             req.Modality,
		AccessMode:           req.AccessMode,
		RoutingStrategy:      req.RoutingStrategy,
		BillingMode:          req.BillingMode,
		InputMicroPer1M:      req.InputMicroPer1M,
		OutputMicroPer1M:     req.OutputMicroPer1M,
		CacheReadMicroPer1M:  req.CacheReadMicroPer1M,
		CacheWriteMicroPer1M: req.CacheWriteMicroPer1M,
		FixedMicro:           req.FixedMicro,
		RetailRevision:       req.RetailRevision,
	}
	if req.StickyEnabled != nil {
		m.StickyEnabled = *req.StickyEnabled
	} else if existing != nil {
		m.StickyEnabled = existing.StickyEnabled
	}
	if req.StickyTTLSec != nil {
		m.StickyTTLSec = *req.StickyTTLSec
	} else if existing != nil {
		m.StickyTTLSec = existing.StickyTTLSec
	}
	if req.MinHoldMicro != nil {
		m.MinHoldMicro = *req.MinHoldMicro
	} else if existing != nil {
		m.MinHoldMicro = existing.MinHoldMicro
	}
	if req.RetailSpecJSON != nil {
		m.RetailSpecJSON = *req.RetailSpecJSON
	} else if existing != nil {
		m.RetailSpecJSON = existing.RetailSpecJSON
	}
	if req.CapabilitiesJSON != nil {
		m.CapabilitiesJSON = *req.CapabilitiesJSON
	} else if existing != nil {
		m.CapabilitiesJSON = existing.CapabilitiesJSON
	}
	if req.VisibleInStorefront != nil {
		m.VisibleInStorefront = *req.VisibleInStorefront
	} else if existing != nil {
		m.VisibleInStorefront = existing.VisibleInStorefront
	}
	if req.Enabled != nil {
		m.Enabled = *req.Enabled
	} else if existing != nil {
		m.Enabled = existing.Enabled
	}
	if req.SortOrder != nil {
		m.SortOrder = *req.SortOrder
	} else if existing != nil {
		m.SortOrder = existing.SortOrder
	}
	return m
}
