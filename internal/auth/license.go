package auth

// LicenseTier identifies the active RelayMux licensing tier.
type LicenseTier string

const (
	LicenseTierCommunityAGPL        LicenseTier = "community_agpl"
	LicenseTierCommercialWhiteLabel LicenseTier = "commercial_whitelabel"
)

// AttributionAllowedHidden enforces GNU AGPL-3.0 Section 7(b):
// frontend project attribution may only be removed under a valid Commercial White-Label License.
func AttributionAllowedHidden(tier LicenseTier) bool {
	return tier == LicenseTierCommercialWhiteLabel
}

// ResolveTier converts the persisted license boolean into an explicit tier.
func ResolveTier(commercialLicense bool) LicenseTier {
	if commercialLicense {
		return LicenseTierCommercialWhiteLabel
	}
	return LicenseTierCommunityAGPL
}
