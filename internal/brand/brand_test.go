package brand

import (
	"context"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

type stubStore struct {
	byHost map[string]domain.BrandConfig
}

func (s stubStore) ResolveBrandByHost(_ context.Context, host string) (domain.BrandConfig, error) {
	if b, ok := s.byHost[domain.NormalizeHost(host)]; ok {
		return b, nil
	}
	return domain.DefaultBrand(), nil
}

func TestResolverAndZeroFOUCSSR(t *testing.T) {
	res := NewResolver(stubStore{
		byHost: map[string]domain.BrandConfig{
			"ai.acme.test": {
				Host:              "ai.acme.test",
				BrandName:         `Acme</script><img src=x>`,
				Subtitle:          "Private AI",
				Description:       "White-label inference",
				AccentDark:        "#10B981",
				AccentLight:       "#059669",
				DefaultTheme:      domain.ThemeLight,
				APIBaseURL:        "https://ai.acme.test/v1",
				CommercialLicense: true,
			},
		},
	}, nil)

	cfg := res.ResolveHost(context.Background(), "localhost:8080", "ai.acme.test:443, proxy.internal")
	if cfg.Host != "ai.acme.test" {
		t.Fatalf("expected ai.acme.test, got %q", cfg.Host)
	}
	if origin := EffectiveOrigin(cfg, "https", "localhost:8080"); origin != "https://ai.acme.test" {
		t.Fatalf("EffectiveOrigin = %q", origin)
	}
	if apiBase := EffectiveAPIBaseURL(cfg, "https", "localhost:8080"); apiBase != "https://ai.acme.test/v1" {
		t.Fatalf("EffectiveAPIBaseURL = %q", apiBase)
	}

	rendered, err := RenderHTML(nil, cfg)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	htmlStr := string(rendered)
	if strings.Contains(htmlStr, `</script><img`) {
		t.Fatal("XSS escape failed in window.__BRAND__ inline JSON")
	}
	if !strings.Contains(htmlStr, `--brand-accent:#10B981`) || !strings.Contains(htmlStr, `"hideAttribution":true`) {
		t.Fatalf("expected injected brand tokens and commercial attribution hide in HTML")
	}
}
