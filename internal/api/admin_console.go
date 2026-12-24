package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pricing"
)

const defaultProxyProbeURL = "https://www.gstatic.com/generate_204"

func decodeStrictJSONBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

func parseQueryInt(r *http.Request, key string, def int) (int, error) {
	if !r.URL.Query().Has(key) {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(key)))
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return n, nil
}

func parseUsageBound(raw string, upper bool) (time.Time, bool) {
	if t, err := time.Parse(time.DateOnly, raw); err == nil {
		t = t.UTC()
		if upper {
			return t.Add(24 * time.Hour), true
		}
		return t, true
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		t = t.UTC()
		if upper {
			return t.Add(time.Nanosecond), true
		}
		return t, true
	}
	return time.Time{}, false
}

// parseUsageDateRange resolves either a relative days window or a custom
// inclusive from/to date range into a half-open [since, until) interval.
// Additive until is a strict RFC3339 exclusive upper bound.
func parseUsageDateRange(r *http.Request, defaultDays int) (days int, since, until time.Time, fromRaw, toRaw, errMsg string) {
	q := r.URL.Query()
	fromRaw = strings.TrimSpace(q.Get("from"))
	toRaw = strings.TrimSpace(q.Get("to"))
	untilRaw := strings.TrimSpace(q.Get("until"))
	days = defaultDays
	daysExplicit := q.Has("days")
	if daysExplicit {
		parsed, err := parseQueryInt(r, "days", defaultDays)
		if err != nil || parsed < 1 || parsed > 365 {
			return 0, time.Time{}, time.Time{}, fromRaw, toRaw, "days must be between 1 and 365"
		}
		days = parsed
	}
	now := time.Now().UTC()
	if fromRaw == "" && toRaw == "" && untilRaw == "" {
		return days, now.AddDate(0, 0, -days), time.Time{}, fromRaw, toRaw, ""
	}
	if fromRaw != "" {
		t, ok := parseUsageBound(fromRaw, false)
		if !ok {
			return 0, time.Time{}, time.Time{}, fromRaw, toRaw, "from and to must use YYYY-MM-DD or RFC3339 format"
		}
		since = t
	}
	if toRaw != "" {
		t, ok := parseUsageBound(toRaw, true)
		if !ok {
			return 0, time.Time{}, time.Time{}, fromRaw, toRaw, "from and to must use YYYY-MM-DD or RFC3339 format"
		}
		until = t
	}
	if untilRaw != "" {
		if toRaw != "" {
			return 0, time.Time{}, time.Time{}, fromRaw, toRaw, "use either to or until, not both"
		}
		t, err := time.Parse(time.RFC3339Nano, untilRaw)
		if err != nil {
			return 0, time.Time{}, time.Time{}, fromRaw, toRaw, "until must use RFC3339 format"
		}
		until = t.UTC()
	}
	if fromRaw == "" && daysExplicit {
		since = now.AddDate(0, 0, -days)
	}
	if !since.IsZero() && !until.IsZero() && !until.After(since) {
		return 0, time.Time{}, time.Time{}, fromRaw, toRaw, "from must be on or before to"
	}
	return days, since, until, fromRaw, toRaw, ""
}

func (s *Server) handleAdminDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	healthStatus := "ok"
	if err := s.fullStore.PingContext(pingCtx); err != nil {
		healthStatus = "degraded"
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	now := time.Now().UTC()
	stats, err := s.fullStore.DashboardStats(ctx, now.Add(-24*time.Hour), now.Add(-7*24*time.Hour))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	providers, err := s.fullStore.ListProviders(ctx, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	openCircuits := []domain.OpenCircuitView{}
	for _, p := range providers {
		if p.CircuitOpenUntil != nil && p.CircuitOpenUntil.After(now) {
			openCircuits = append(openCircuits, domain.OpenCircuitView{ProviderID: p.ID, ProviderName: p.Name, CircuitOpenUntil: *p.CircuitOpenUntil, LastError: p.LastError})
		}
	}
	alerts, err := s.collectMarginAlerts(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	recentAlerts := alerts
	if len(recentAlerts) > 10 {
		recentAlerts = recentAlerts[:10]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"health":                     map[string]any{"status": healthStatus, "database": string(s.fullStore.Driver())},
		"base_currency":              cfg.BaseCurrency,
		"last_24h":                   stats.Last24h,
		"last_7d":                    stats.Last7d,
		"open_circuits":              openCircuits,
		"margin_guard_blocks_24h":    stats.MarginGuardBlocks24h,
		"margin_alerts_count":        len(alerts),
		"active_async_tasks":         stats.ActiveAsyncTasks,
		"active_users_count":         stats.ActiveUsersCount,
		"active_subscriptions_count": stats.ActiveSubscriptionsCount,
		"recent_alerts":              recentAlerts,
	})
}

func (s *Server) collectMarginAlerts(ctx context.Context) ([]domain.MarginRouteAlert, error) {
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		return nil, err
	}
	fx, err := s.fullStore.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	models, err := s.fullStore.ListModels(ctx, false)
	if err != nil {
		return nil, err
	}
	alerts := []domain.MarginRouteAlert{}
	for _, m := range models {
		retail, retailErr := pricing.Retail(m)
		routes, err := s.fullStore.ListRoutesForModel(ctx, m.ID, false)
		if err != nil {
			return nil, err
		}
		for _, rp := range routes {
			route := rp.Route
			if !route.Enabled {
				continue
			}
			if cfg.BaseCurrency.Valid() && route.CostSpecJSON != "{}" {
				purchase, pErr := pricing.Procurement(route.CostSpecJSON, cfg.BaseCurrency, fx)
				if pErr != nil {
					alerts = append(alerts, domain.MarginRouteAlert{ModelID: m.ID, RouteID: route.ID, ProviderName: rp.Provider.Name, Status: "cost_unknown", AllowLossyFailover: route.AllowLossyFailover})
					continue
				}
				if retailErr == nil {
					if gErr := purchase.Guard(retail, cfg.MarginFloorBPS); errors.Is(gErr, domain.ErrMarginInversion) {
						status := "margin_inversion"
						if route.AllowLossyFailover {
							status = "lossy_override"
						}
						alerts = append(alerts, domain.MarginRouteAlert{ModelID: m.ID, RouteID: route.ID, ProviderName: rp.Provider.Name, Status: status, AllowLossyFailover: route.AllowLossyFailover})
					}
				}
			} else if route.CostSpecJSON == "{}" {
				alerts = append(alerts, domain.MarginRouteAlert{ModelID: m.ID, RouteID: route.ID, ProviderName: rp.Provider.Name, Status: "cost_unknown", AllowLossyFailover: route.AllowLossyFailover})
			}
		}
	}
	return alerts, nil
}

func (s *Server) handleAdminListUsage(w http.ResponseWriter, r *http.Request) {
	days, since, until, fromRaw, toRaw, errMsg := parseUsageDateRange(r, 7)
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
	limit, err := parseQueryInt(r, "limit", 50)
	if err != nil || limit < 1 || limit > 200 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "limit must be between 1 and 200", "")
		return
	}
	offset, err := parseQueryInt(r, "offset", 0)
	if err != nil || offset < 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "offset must be zero or greater", "")
		return
	}
	q := r.URL.Query()
	f := domain.UsageFilter{
		Since:      since,
		Until:      until,
		UserID:     strings.TrimSpace(q.Get("user_id")),
		ModelID:    strings.TrimSpace(q.Get("model_id")),
		ProviderID: strings.TrimSpace(q.Get("provider_id")),
		Status:     strings.TrimSpace(q.Get("status")),
		ErrorCode:  strings.TrimSpace(q.Get("error_code")),
		Limit:      limit,
		Offset:     offset,
	}
	if q.Has("session_source") {
		source := q.Get("session_source")
		f.SessionSource = &source
	}
	items, summary, total, err := s.fullStore.ListAdminUsage(r.Context(), f)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	resp := map[string]any{
		"data": items, "summary": summary, "total": total, "limit": limit, "offset": offset, "days": days,
	}
	if fromRaw != "" {
		resp["from"] = fromRaw
	}
	if toRaw != "" {
		resp["to"] = toRaw
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAdminUsageDetail(w http.ResponseWriter, r *http.Request) {
	rec, attempts, err := s.fullStore.GetUsageByRequestID(r.Context(), r.PathValue("request_id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	var settledCost int64
	for _, a := range attempts {
		if a.Status == "settled" {
			settledCost += a.CostMicro
		}
	}
	revenue := rec.ChargeMicro
	item := domain.AdminUsageItem{UsageRecord: rec, SessionSource: rec.SessionSource, SettledCostMicro: settledCost, ProfitMicro: revenue - settledCost}
	writeJSON(w, http.StatusOK, map[string]any{
		"record":             item,
		"attempts":           attempts,
		"revenue_micro":      revenue,
		"settled_cost_micro": settledCost,
		"profit_micro":       item.ProfitMicro,
		"margin_bps":         computeMarginBPS(revenue, settledCost),
	})
}

func (s *Server) handleAdminUserDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	user, err := s.fullStore.GetUserByID(ctx, id)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	balance, err := s.ledger.BalanceSummary(ctx, id)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	override, hasOverride, err := s.fullStore.GetUserTierOverride(ctx, id)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	effectiveLimits, err := s.fullStore.ResolveEffectiveUserLimits(ctx, id)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	effectiveTier, err := s.fullStore.GetAccessTier(ctx, effectiveLimits.TierID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	keys, err := s.fullStore.ListAPIKeys(ctx, id)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	subscriptions, _, err := s.fullStore.ListAdminSubscriptions(ctx, domain.AdminSubscriptionFilter{UserID: id, Limit: 50})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	recentLedger, err := s.fullStore.ListUserLedgerEntries(ctx, id, 20)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	recentUsage, _, _, err := s.fullStore.ListAdminUsage(ctx, domain.UsageFilter{UserID: id, Limit: 20})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	var explicitOverride any
	if hasOverride {
		explicitOverride = override
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":              user,
		"balance":           balance,
		"explicit_override": explicitOverride,
		"effective_tier":    effectiveTier,
		"effective_limits":  effectiveLimits,
		"keys":              keys,
		"subscriptions":     subscriptions,
		"recent_ledger":     recentLedger,
		"recent_usage":      recentUsage,
	})
}

func (s *Server) handleAdminSetUserStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid user status payload", "")
		return
	}
	user, revoked, err := s.fullStore.SetUserStatus(r.Context(), adminActor(r), r.PathValue("id"), body.Status)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "revoked_sessions": revoked})
}

func (s *Server) handleAdminResetUserPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NewPassword string `json:"new_password"`
		Password    string `json:"password"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 8192); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid password reset payload", "")
		return
	}
	if body.NewPassword != "" && body.Password != "" && body.NewPassword != body.Password {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "provide either new_password or password", "")
		return
	}
	newPassword := body.NewPassword
	if newPassword == "" {
		newPassword = body.Password
	}
	actor := adminActor(r)
	targetID := strings.TrimSpace(r.PathValue("id"))
	var keepTokenHash string
	if targetID == actor.UserID {
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
			keepTokenHash = auth.HashSecret(cookie.Value)
		}
	}
	user, revoked, err := s.auth.AdminResetUserPassword(r.Context(), actor, targetID, newPassword, keepTokenHash)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"user":             user,
		"revoked_sessions": revoked,
	})
}

func (s *Server) handleAdminTestProxy(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "proxy test does not accept request fields", "")
		return
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "proxy test does not accept request fields", "")
		return
	}
	proxy, err := s.fullStore.GetProxy(r.Context(), r.PathValue("id"), true)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	probeURL := strings.TrimSpace(s.proxyProbeURL)
	if probeURL == "" {
		probeURL = defaultProxyProbeURL
	}
	reqCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, probeURL, nil)
	if err != nil {
		writeProtocolError(w, "", http.StatusInternalServerError, "internal_error", "invalid probe endpoint", "")
		return
	}
	started := time.Now()
	resp, err := s.egress.Do(req, egress.RequestOptions{
		Mode:         domain.EgressProxyRequired,
		ProxyRecord:  &proxy,
		ExtraSecrets: []string{proxy.Password},
	})
	result := domain.ProxyTestResult{LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		result.Error = egress.ScrubCredentials(err.Error(), proxy.Password, proxy.Username)
		writeJSON(w, http.StatusOK, result)
		return
	}
	_ = resp.Body.Close()
	result.StatusCode = resp.StatusCode
	result.OK = resp.StatusCode >= 200 && resp.StatusCode < 400
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleAdminChangePassword(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 8192); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid password payload", "")
		return
	}
	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "session required", "")
		return
	}
	revoked, err := s.auth.ChangePassword(r.Context(), sessionUser(r.Context()).ID,
		body.CurrentPassword, body.NewPassword, auth.HashSecret(cookie.Value))
	if err != nil {
		if errors.Is(err, domain.ErrUnauthorized) {
			writeProtocolError(w, "", http.StatusUnauthorized, "invalid_credentials", "current password is incorrect", "")
			return
		}
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked_sessions": revoked})
}
