package api

import (
	"github.com/RelayMux/relaymux/internal/brand"
	"github.com/RelayMux/relaymux/internal/domain"
)

// RenderBrandedHTML delegates zero-FOUC brand injection to the L1 brand package.
func RenderBrandedHTML(rawHTML []byte, rawBrand domain.BrandConfig) ([]byte, error) {
	return brand.RenderHTML(rawHTML, rawBrand)
}
