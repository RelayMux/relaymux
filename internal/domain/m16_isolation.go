package domain

import (
	"net/url"
	"regexp"
	"strings"
)

// ProviderConnectionGate is the live egress policy of the compute connection that owns a provider.
// Missing means the bound connection row no longer exists.
type ProviderConnectionGate struct {
	Missing    bool
	Enabled    bool
	EgressMode EgressMode
	ProxyID    *string
}

// OwnerRef names an object that references another one in Admin conflict and ownership views.
type OwnerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// IsolationNameRE validates per-account synthetic hostnames and namespace prefixes.
var IsolationNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,62}$`)

var managedComputeHostSuffixes = []string{".modal.run", ".modal.com"}

// IsManagedComputeHost reports whether a provider base URL points at a managed GPU platform endpoint
// whose egress must stay bound to the owning compute account.
func IsManagedComputeHost(baseURL string) bool {
	host := ProviderHost(baseURL)
	for _, suffix := range managedComputeHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// ProviderHost returns the lower-cased host of a provider base URL, or "" when unparsable.
func ProviderHost(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
