package auth

import "testing"

func TestAttributionAllowedHidden(t *testing.T) {
	if AttributionAllowedHidden(LicenseTierCommunityAGPL) {
		t.Fatal("community AGPL tier must not hide attribution")
	}
	if AttributionAllowedHidden(LicenseTier("unknown")) {
		t.Fatal("unknown tier must default to preserving attribution")
	}
	if !AttributionAllowedHidden(LicenseTierCommercialWhiteLabel) {
		t.Fatal("commercial white-label tier must permit hiding attribution")
	}
	if got := ResolveTier(false); got != LicenseTierCommunityAGPL {
		t.Fatalf("ResolveTier(false) = %q, want %q", got, LicenseTierCommunityAGPL)
	}
	if got := ResolveTier(true); got != LicenseTierCommercialWhiteLabel {
		t.Fatalf("ResolveTier(true) = %q, want %q", got, LicenseTierCommercialWhiteLabel)
	}
}
