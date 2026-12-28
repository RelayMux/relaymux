package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeCORSOrigin(t *testing.T) {
	valid := []struct {
		name string
		raw  string
		want string
	}{
		{"wildcard", "*", "*"},
		{"https_default_port", "https://App.ImmersiveTranslate.COM:443/", "https://app.immersivetranslate.com"},
		{"http_default_port", "http://Example.Test:80", "http://example.test"},
		{"http_custom_port", "http://localhost:5173/", "http://localhost:5173"},
		{"ipv6_default_port", "https://[::1]:443", "https://[::1]"},
		{"ipv6_custom_port", "http://[::1]:8080", "http://[::1]:8080"},
		{"chrome_extension", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"},
		{"chrome_extension_uppercase_slash", "CHROME-EXTENSION://BPOADFKCBJBFHFODIOGCNHHHpibjhbnh/", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"},
		{"moz_extension_uuid", "moz-extension://12345678-1234-1234-1234-123456789ABC", "moz-extension://12345678-1234-1234-1234-123456789abc"},
		{"safari_web_extension_dots_underscore", "safari-web-extension://com.example_ext-01", "safari-web-extension://com.example_ext-01"},
		{"edge_extension_alias_folded", "extension://amkbmndfnliijdhojkpoglbnaaahippg", "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg"},
		{"edge_extension_alias_upper_slash", "Extension://AMKBMNDFNLIIJDHOJKPOGLBNAAAHIPPG/", "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg"},
		{"extension_max_host_len", "chrome-extension://" + strings.Repeat("a", maxExtensionHostLength), "chrome-extension://" + strings.Repeat("a", maxExtensionHostLength)},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeCORSOrigin(tc.raw)
			if err != nil {
				t.Fatalf("NormalizeCORSOrigin(%q) unexpected err: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeCORSOrigin(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"spaces", "   "},
		{"null", "null"},
		{"file_scheme", "file:///etc/passwd"},
		{"javascript_scheme", "javascript:alert(1)"},
		{"data_scheme", "data:text/html,hi"},
		{"ws_scheme", "ws://example.com"},
		{"wss_scheme", "wss://example.com"},
		{"ftp_scheme", "ftp://example.com"},
		{"http_with_path", "https://example.com/v1"},
		{"extension_empty_host", "chrome-extension://"},
		{"extension_with_port", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh:443"},
		{"extension_trailing_colon", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh:"},
		{"edge_alias_with_port", "extension://amkbmndfnliijdhojkpoglbnaaahippg:8080"},
		{"extension_with_path", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh/popup.html"},
		{"extension_with_query", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh?a=1"},
		{"extension_with_empty_query", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh?"},
		{"extension_with_fragment", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh#sec"},
		{"extension_with_userinfo", "chrome-extension://user@bpoadfkcbjbfhfodiogcnhhhpibjhbnh"},
		{"extension_host_too_long", "chrome-extension://" + strings.Repeat("a", maxExtensionHostLength+1)},
		{"extension_dot_host", "chrome-extension://."},
		{"extension_dotdot_host", "chrome-extension://.."},
		{"extension_invalid_char", "chrome-extension://bad$host"},
		{"extension_percent_encoded", "chrome-extension://%61bc"},
		{"extension_non_ascii", "chrome-extension://扩展"},
		{"control_char_crlf", "chrome-extension://abc\r\n"},
		{"control_char_nul", "chrome-extension://ab\x00c"},
		{"interior_space", "chrome-extension://ab c"},
	}
	for _, tc := range invalid {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if got, err := NormalizeCORSOrigin(tc.raw); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("NormalizeCORSOrigin(%q) = (%q, %v), want ErrInvalidConfig", tc.raw, got, err)
			}
		})
	}
}

func TestNormalizeCORSOriginsDeduplicatesEdgeAlias(t *testing.T) {
	got, err := NormalizeCORSOrigins([]string{
		"extension://amkbmndfnliijdhojkpoglbnaaahippg",
		"chrome-extension://AMKBMNDFNLIIJDHOJKPOGLBNAAAHIPPG/",
		"moz-extension://1234-5678",
		"*",
	})
	if err != nil {
		t.Fatalf("NormalizeCORSOrigins: %v", err)
	}
	want := []string{
		"chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg",
		"moz-extension://1234-5678",
		"*",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("NormalizeCORSOrigins = %v, want %v", got, want)
	}
}

func TestParseCORSAllowedOriginsEnv(t *testing.T) {
	// Blank/unset defaults to wildcard "*".
	for _, raw := range []string{"", "   "} {
		got, err := ParseCORSAllowedOriginsEnv(raw)
		if err != nil || !slices.Equal(got, []string{"*"}) {
			t.Fatalf("ParseCORSAllowedOriginsEnv(%q) = (%v, %v), want ([\"*\"], nil)", raw, got, err)
		}
	}

	// Explicit disable keywords return a non-nil empty slice.
	for _, raw := range []string{"none", "NONE", " off ", "Disabled"} {
		got, err := ParseCORSAllowedOriginsEnv(raw)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("ParseCORSAllowedOriginsEnv(%q) = (%#v, %v), want (non-nil empty slice, nil)", raw, got, err)
		}
	}

	// Comma-separated origins normalize and fold Edge extension aliases.
	got, err := ParseCORSAllowedOriginsEnv("https://Studio.Example.Test/, extension://amkbmndfnliijdhojkpoglbnaaahippg")
	want := []string{"https://studio.example.test", "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ParseCORSAllowedOriginsEnv valid list = (%v, %v), want (%v, nil)", got, err, want)
	}

	// Mixing disable sentinel with origins or invalid entries fails closed.
	for _, bad := range []string{"none, https://a.example.test", "https://a.example.test,", "https://a.example.test/path"} {
		if _, err := ParseCORSAllowedOriginsEnv(bad); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("ParseCORSAllowedOriginsEnv(%q) err = %v, want ErrInvalidConfig", bad, err)
		}
	}
}
