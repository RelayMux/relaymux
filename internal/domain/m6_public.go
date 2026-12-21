package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Public M6 console configuration and anonymized marketplace metric limits.
const (
	MaxConsoleFAQItems              = 30
	MaxConsoleGatewayEndpoints      = 10
	maxConsoleFAQQuestionRunes      = 400
	maxConsoleFAQAnswerRunes        = 3000
	maxConsoleEndpointNameRunes     = 100
	maxConsoleEndpointDescRunes     = 400
	maxConsoleEndpointURLBytes      = 2048
	maxConsoleFooterURLBytes        = 512
	maxPublicMetricSparklineBuckets = 24
)

// FAQItem is a plain-text question/answer pair rendered on the public storefront.
type FAQItem struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// GatewayEndpoint is a public, credential-free HTTP(S) endpoint entry.
type GatewayEndpoint struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
}

type FooterLinksConfig struct {
	TermsURL     string `json:"terms_url,omitempty"`
	PrivacyURL   string `json:"privacy_url,omitempty"`
	SupportURL   string `json:"support_url,omitempty"`
	CommunityURL string `json:"community_url,omitempty"`
}

// UnmarshalJSON accepts the empty string as another way to clear all links.
func (f *FooterLinksConfig) UnmarshalJSON(raw []byte) error {
	type fields FooterLinksConfig
	var next fields
	if !bytes.Equal(raw, []byte(`""`)) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&next); err != nil {
			return err
		}
	}
	*f = FooterLinksConfig(next)
	return nil
}

func (c ConsoleConfig) FooterLinksValue() FooterLinksConfig {
	if c.FooterLinks == nil {
		return FooterLinksConfig{}
	}
	return *c.FooterLinks
}

func (c ConsoleConfig) validateFooterLinks() error {
	f := c.FooterLinksValue()
	for _, link := range []struct{ field, url string }{
		{"terms_url", f.TermsURL},
		{"privacy_url", f.PrivacyURL},
		{"support_url", f.SupportURL},
		{"community_url", f.CommunityURL},
	} {
		if link.url == "" {
			continue
		}
		if err := validatePublicHTTPURL(link.url, maxConsoleFooterURLBytes); err != nil {
			return fmt.Errorf("%w: footer_links.%s %v", ErrInvalidConfig, link.field, err)
		}
	}
	return nil
}

func (c ConsoleConfig) validateRedeemPurchaseURL() error {
	if c.RedeemPurchaseURL == "" {
		return nil
	}
	if err := validatePublicHTTPURL(c.RedeemPurchaseURL, maxConsoleFooterURLBytes); err != nil {
		return fmt.Errorf("%w: redeem_purchase_url %v", ErrInvalidConfig, err)
	}
	return nil
}

// PublicModelMetrics is anonymized 24h storefront telemetry for one model.
// Pointer fields are null when there are no samples in the rolling window.
type PublicModelMetrics struct {
	ID             string   `json:"id"`
	SuccessRateBPS *int64   `json:"success_rate_bps"`
	AvgLatencyMs   *int64   `json:"avg_latency_ms"`
	AvgTPS         *float64 `json:"avg_tps"`
	Sparkline24h   []*int64 `json:"sparkline_24h"`
}

// FAQList returns a non-nil copy of the configured FAQ items for JSON output.
func (c ConsoleConfig) FAQList() []FAQItem {
	out := make([]FAQItem, 0)
	if c.FAQItems != nil {
		out = append(out, (*c.FAQItems)...)
	}
	return out
}

// GatewayEndpointList returns a non-nil copy of the configured public endpoints.
func (c ConsoleConfig) GatewayEndpointList() []GatewayEndpoint {
	out := make([]GatewayEndpoint, 0)
	if c.GatewayEndpoints != nil {
		out = append(out, (*c.GatewayEndpoints)...)
	}
	return out
}

func (c ConsoleConfig) validateFAQItems() error {
	if c.FAQItems == nil {
		return nil
	}
	items := *c.FAQItems
	if len(items) > MaxConsoleFAQItems {
		return fmt.Errorf("%w: faq_items allows at most %d items", ErrInvalidConfig, MaxConsoleFAQItems)
	}
	for i, item := range items {
		q := strings.TrimSpace(item.Question)
		a := strings.TrimSpace(item.Answer)
		if q == "" || a == "" {
			return fmt.Errorf("%w: faq_items[%d] requires non-empty question and answer", ErrInvalidConfig, i)
		}
		if err := validatePlainText(q, maxConsoleFAQQuestionRunes, false); err != nil {
			return fmt.Errorf("%w: faq_items[%d].question %v", ErrInvalidConfig, i, err)
		}
		if err := validatePlainText(a, maxConsoleFAQAnswerRunes, true); err != nil {
			return fmt.Errorf("%w: faq_items[%d].answer %v", ErrInvalidConfig, i, err)
		}
	}
	return nil
}

func (c ConsoleConfig) validateGatewayEndpoints() error {
	if c.GatewayEndpoints == nil {
		return nil
	}
	endpoints := *c.GatewayEndpoints
	if len(endpoints) > MaxConsoleGatewayEndpoints {
		return fmt.Errorf("%w: gateway_endpoints allows at most %d items", ErrInvalidConfig, MaxConsoleGatewayEndpoints)
	}
	for i, ep := range endpoints {
		name := strings.TrimSpace(ep.Name)
		desc := strings.TrimSpace(ep.Description)
		if name == "" {
			return fmt.Errorf("%w: gateway_endpoints[%d].name is required", ErrInvalidConfig, i)
		}
		if err := validatePlainText(name, maxConsoleEndpointNameRunes, false); err != nil {
			return fmt.Errorf("%w: gateway_endpoints[%d].name %v", ErrInvalidConfig, i, err)
		}
		if desc != "" {
			if err := validatePlainText(desc, maxConsoleEndpointDescRunes, true); err != nil {
				return fmt.Errorf("%w: gateway_endpoints[%d].description %v", ErrInvalidConfig, i, err)
			}
		}
		if err := validateGatewayEndpointURL(ep.URL); err != nil {
			return fmt.Errorf("%w: gateway_endpoints[%d].url %v", ErrInvalidConfig, i, err)
		}
	}
	return nil
}

func validatePlainText(raw string, maxRunes int, allowLineBreaks bool) error {
	if !utf8.ValidString(raw) {
		return fmt.Errorf("must be valid UTF-8 plain text")
	}
	if n := utf8.RuneCountInString(raw); n > maxRunes {
		return fmt.Errorf("must be at most %d characters", maxRunes)
	}
	if strings.ContainsAny(raw, "<>") {
		return fmt.Errorf("must be plain text without HTML markup")
	}
	for _, r := range raw {
		if r == '\n' || r == '\r' || r == '\t' {
			if allowLineBreaks {
				continue
			}
			return fmt.Errorf("must be single-line plain text")
		}
		if unicode.IsControl(r) {
			return fmt.Errorf("must not contain control characters")
		}
	}
	return nil
}

func validateGatewayEndpointURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fmt.Errorf("is required")
	}
	return validatePublicHTTPURL(s, maxConsoleEndpointURLBytes)
}

func validatePublicHTTPURL(s string, maxBytes int) error {
	if len(s) > maxBytes {
		return fmt.Errorf("must be at most %d bytes", maxBytes)
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("must not contain whitespace or control characters")
		}
	}
	if strings.ContainsAny(s, "<>\"\\") {
		return fmt.Errorf("must be a valid http:// or https:// URL")
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("must be a valid http:// or https:// URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("must use http:// or https://")
	}
	if u.User != nil {
		return fmt.Errorf("must not contain credentials")
	}
	if u.RawQuery != "" {
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return fmt.Errorf("contains an invalid query string")
		}
		for key := range values {
			if isSensitiveQueryParam(key) {
				return fmt.Errorf("must not contain secret query parameters")
			}
		}
	}
	return nil
}

func isSensitiveQueryParam(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	switch k {
	case "key", "auth", "authorization":
		return true
	}
	for _, marker := range []string{
		"secret", "token", "password", "passwd", "credential", "signature",
		"api_key", "apikey", "api-key", "access_key", "access-key", "private_key", "private-key",
	} {
		if strings.Contains(k, marker) {
			return true
		}
	}
	return strings.HasSuffix(k, "_key") || strings.HasSuffix(k, "-key")
}
