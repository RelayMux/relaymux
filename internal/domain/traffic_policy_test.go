package domain

import (
	"errors"
	"testing"
)

func TestModelTrafficPolicyValidationAndResolution(t *testing.T) {
	norm, err := NormalizeTrafficPolicyJSON("")
	if err != nil || norm != "{}" {
		t.Fatalf("empty normalize = %q, %v; want {}, nil", norm, err)
	}

	raw := `{
		"user_max_concurrency": 10,
		"user_rpm_limit": 180,
		"user_tpm_limit": 500000,
		"user_queue_wait_ms": 2000,
		"retry_times": 2,
		"tier_overrides": {
			"Pro": {"user_max_concurrency": 25, "user_rpm_limit": 400},
			"empty": {}
		}
	}`
	norm, err = NormalizeTrafficPolicyJSON(raw)
	if err != nil {
		t.Fatalf("NormalizeTrafficPolicyJSON: %v", err)
	}
	parsed, err := ParseModelTrafficPolicy(norm)
	if err != nil {
		t.Fatalf("ParseModelTrafficPolicy: %v", err)
	}
	if _, hasEmpty := parsed.TierOverrides["empty"]; hasEmpty {
		t.Fatalf("expected all-zero tier override to be dropped, got %+v", parsed.TierOverrides)
	}

	std := parsed.ResolveForTier("standard")
	if std.UserMaxConcurrency != 10 || std.UserRPMLimit != 180 || std.UserTPMLimit != 500000 ||
		std.UserQueueWaitMs != 2000 || std.RetryTimes != 2 || std.RetryBackoffMs != DefaultRetryBackoffMs {
		t.Fatalf("unexpected standard resolution: %+v", std)
	}
	pro := parsed.ResolveForTier("PRO")
	if pro.UserMaxConcurrency != 25 || pro.UserRPMLimit != 400 || pro.UserTPMLimit != 500000 || pro.UserQueueWaitMs != 2000 {
		t.Fatalf("unexpected pro resolution: %+v", pro)
	}

	invalid := []string{
		`{"unknown_key": 1}`,
		`{"user_max_concurrency": -1}`,
		`{"user_queue_wait_ms": 10001}`,
		`{"retry_times": 4}`,
		`{"retry_backoff_ms": 10}`,
		`{"retry_backoff_ms": 3000}`,
		`{"tier_overrides": {"": {"user_rpm_limit": 10}}}`,
		`{"tier_overrides": {"Pro": {"user_rpm_limit": 10}, "pro": {"user_rpm_limit": 20}}}`,
		`{"tier_overrides": {"pro": {"user_queue_wait_ms": 15000}}}`,
	}
	for _, s := range invalid {
		if _, err := NormalizeTrafficPolicyJSON(s); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig for %s, got %v", s, err)
		}
	}

	if err := ValidateProviderShaping(100, 100000, 5000, 50); err != nil {
		t.Fatalf("valid provider shaping failed: %v", err)
	}
	for _, bad := range [][4]int{
		{-1, 0, 0, 0},
		{0, -1, 0, 0},
		{0, 0, 10001, 0},
		{0, 0, 0, 2001},
	} {
		if err := ValidateProviderShaping(bad[0], bad[1], bad[2], bad[3]); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig for %v, got %v", bad, err)
		}
	}
}
