package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

// optionalNullableString distinguishes an omitted JSON field from an explicit null or empty string.
type optionalNullableString struct {
	Set   bool
	Value *string
}

func (o *optionalNullableString) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		o.Value = nil
		return nil
	}
	o.Value = &s
	return nil
}

// Admin-only ownership views. They add names and counts, never credentials, tokens or proxy passwords.

type adminProviderView struct {
	domain.Provider
	store.ProviderOwnership
}

type adminRouteView struct {
	Route               domain.ModelRoute `json:"route"`
	Provider            adminProviderView `json:"provider"`
	ProviderName        string            `json:"provider_name"`
	ComputeConnectionID *string           `json:"compute_connection_id"`
	store.ProviderOwnership
}

type adminConnectionView struct {
	domain.ComputeConnection
	store.ConnectionUsage
	Billing *domain.ComputeBillingPeriodSnapshot `json:"billing,omitempty"`
}

type adminDeploymentView struct {
	domain.ComputeDeployment
	compute.ScaledownView
	ConnectionName       string                            `json:"connection_name"`
	ConnectionNamespace  string                            `json:"connection_namespace"`
	ConnectionEgressMode domain.EgressMode                 `json:"connection_egress_mode"`
	ProxyName            string                            `json:"proxy_name"`
	Billing              *compute.ComputeBillingAllocation `json:"billing,omitempty"`
}

type adminProxyView struct {
	domain.EgressProxy
	BoundConnectionID   string `json:"bound_connection_id"`
	BoundConnectionName string `json:"bound_connection_name"`
}

func (s *Server) handleAdminListProviders(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListProviders(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	owners, err := s.fullStore.ProviderOwnerships(r.Context(), items)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]adminProviderView, 0, len(items))
	for _, p := range items {
		out = append(out, adminProviderView{Provider: p, ProviderOwnership: owners[p.ID]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) handleAdminListRoutes(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListRoutesForModel(r.Context(), r.PathValue("id"), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	providers := make([]domain.Provider, 0, len(items))
	for _, it := range items {
		providers = append(providers, it.Provider)
	}
	owners, err := s.fullStore.ProviderOwnerships(r.Context(), providers)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]adminRouteView, 0, len(items))
	for _, it := range items {
		o := owners[it.Provider.ID]
		out = append(out, adminRouteView{
			Route: it.Route, Provider: adminProviderView{Provider: it.Provider, ProviderOwnership: o},
			ProviderName: it.Provider.Name, ComputeConnectionID: it.Provider.ComputeConnectionID, ProviderOwnership: o,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) handleAdminListComputeConnections(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListComputeConnections(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	usage, err := s.fullStore.ConnectionUsages(r.Context(), items)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	bills, err := s.compute.ComputeBillingConnections(r.Context(), computeBillingPeriod(r), items)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]adminConnectionView, 0, len(items))
	for _, c := range items {
		view := adminConnectionView{ComputeConnection: c, ConnectionUsage: usage[c.ID]}
		if bill, ok := bills[c.ID]; ok {
			bill.Resources = nil
			view.Billing = &bill
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) handleAdminListComputeDeployments(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListComputeDeployments(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	conns, err := s.fullStore.ListComputeConnections(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	usage, err := s.fullStore.ConnectionUsages(r.Context(), conns)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	byID := make(map[string]domain.ComputeConnection, len(conns))
	for _, c := range conns {
		byID[c.ID] = c
	}
	bills, err := s.compute.ComputeBillingAllocations(r.Context(), computeBillingPeriod(r), conns, items)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]adminDeploymentView, 0, len(items))
	for _, d := range items {
		c := byID[d.ConnectionID]
		view := adminDeploymentView{
			ComputeDeployment: d, ScaledownView: s.compute.DeploymentScaledownView(r.Context(), d),
			ConnectionName: c.Name, ConnectionNamespace: c.NamespacePrefix,
			ConnectionEgressMode: c.EgressMode, ProxyName: usage[c.ID].ProxyName,
		}
		if bill, ok := bills.Deployments[d.ID]; ok {
			view.Billing = &bill
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) handleAdminListProxies(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListProxies(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	owners, err := s.fullStore.ProxyOwners(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]adminProxyView, 0, len(items))
	for _, p := range items {
		o := owners[p.ID]
		out = append(out, adminProxyView{EgressProxy: p, BoundConnectionID: o.ID, BoundConnectionName: o.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

// defaultModalAppName prefixes new Modal deployments with the account namespace and rejects shared names.
func defaultModalAppName(conn domain.ComputeConnection, slug, appName string) (string, bool) {
	appName = strings.ToLower(strings.TrimSpace(appName))
	if conn.Driver != domain.ComputeDriverModal {
		if appName == "" {
			appName = strings.ToLower(strings.TrimSpace(slug))
		}
		return appName, true
	}
	prefix := conn.NamespacePrefix + "-"
	if appName == "" {
		appName = prefix + strings.ToLower(strings.TrimSpace(slug))
	}
	if len(appName) > 63 {
		appName = strings.TrimRight(appName[:63], "-")
	}
	return appName, conn.NamespacePrefix != "" && strings.HasPrefix(appName, prefix) && !strings.Contains(appName, "relaymux")
}
