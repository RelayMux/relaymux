package auth

import (
	"path"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// MatchModelScope checks whether modelID satisfies at least one allowlist pattern.
// When ignoreBareWildcard is true (enforced for whitelist_only models), a bare "*"
// pattern is explicitly ignored so wildcard tiers or keys cannot escalate access.
func MatchModelScope(patterns []string, modelID string, ignoreBareWildcard bool) bool {
	target := strings.TrimSpace(modelID)
	if target == "" || len(patterns) == 0 {
		return false
	}
	for _, raw := range patterns {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		if pat == "*" {
			if ignoreBareWildcard {
				continue
			}
			return true
		}
		if pat == target {
			return true
		}
		if strings.ContainsAny(pat, "*?") {
			if matched, err := path.Match(pat, target); err == nil && matched {
				return true
			}
		}
	}
	return false
}

// CheckModelAccess enforces AccessTier ∩ APIKeyScope, strictly blocking bare "*" on whitelist_only models.
func CheckModelAccess(model domain.Model, tierAllowed, keyAllowed []string) bool {
	ignoreBare := model.AccessMode == domain.AccessWhitelistOnly
	return MatchModelScope(tierAllowed, model.ID, ignoreBare) &&
		MatchModelScope(keyAllowed, model.ID, ignoreBare)
}
