package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/ratelimit"
)

const maxUpstreamErrorMessage = 500

var privateSessionDiagnostic = regexp.MustCompile(`(?i)command[ -]?code|session_source`)

// sanitizeUpstreamError keeps the actionable upstream hint (e.g. "max_tokens too large")
// while stripping upstream model ids, provider hosts, and credentials so white-label
// customers never learn which vendor serves them.
func sanitizeUpstreamError(raw []byte, p domain.Provider, upstreamModel, canonicalModel string, sessionIDs ...string) string {
	msg := extractUpstreamErrorMessage(raw)
	if msg == "" {
		return "upstream rejected the request"
	}
	if upstreamModel != "" && canonicalModel != "" {
		msg = strings.ReplaceAll(msg, upstreamModel, canonicalModel)
	}
	if base := strings.TrimSpace(p.BaseURL); base != "" {
		msg = strings.ReplaceAll(msg, base, "[upstream]")
		if u, err := url.Parse(base); err == nil && u.Host != "" {
			msg = strings.ReplaceAll(msg, u.Host, "[upstream]")
		}
	}
	msg = egress.ScrubCredentials(msg, p.APIKey)
	for _, id := range sessionIDs {
		if id != "" {
			msg = strings.ReplaceAll(msg, id, "[session]")
		}
	}
	if h := p.OutboundProfile.SessionIDHeader; h != "" {
		msg = regexp.MustCompile("(?i)"+regexp.QuoteMeta(h)).ReplaceAllString(msg, "[session]")
	}
	if privateSessionDiagnostic.MatchString(msg) {
		return "upstream rejected the request"
	}
	if len(msg) > maxUpstreamErrorMessage {
		msg = msg[:maxUpstreamErrorMessage]
	}
	return msg
}

func extractUpstreamErrorMessage(raw []byte) string {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	switch e := obj["error"].(type) {
	case map[string]any:
		if m, ok := e["message"].(string); ok {
			return strings.TrimSpace(m)
		}
	case string:
		return strings.TrimSpace(e)
	}
	if m, ok := obj["message"].(string); ok {
		return strings.TrimSpace(m)
	}
	return ""
}

// emittedContent separates visible text (incl. tool arguments) from reasoning for usage fallback.
func emittedContent(resp protocol.CanonicalResponse) (text, thinking string) {
	var tb, rb strings.Builder
	for _, p := range resp.Parts {
		switch p.Type {
		case "thinking":
			rb.WriteString(p.Text)
		case "tool_call":
			tb.WriteString(p.Arguments)
		default:
			tb.WriteString(p.Text)
		}
	}
	return tb.String(), rb.String()
}

func newRequestID() string {
	var b [10]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

func writeProtocolError(w http.ResponseWriter, proto domain.ProtocolType, status int, code, msg, reqID string) {
	if reqID != "" {
		w.Header().Set("X-RelayMux-Request-Id", reqID)
	}
	if proto == domain.ProtocolAnthropic {
		writeJSON(w, status, map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    code,
				"message": msg,
			},
		})
		return
	}
	if proto == domain.ProtocolGemini {
		writeJSON(w, status, map[string]any{"error": map[string]any{
			"code": status, "status": geminiErrorStatus(status), "message": msg,
			"details": []map[string]string{{
				"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": strings.ToUpper(code),
			}},
		}})
		return
	}
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"type":       code,
			"code":       code,
			"message":    msg,
			"request_id": reqID,
		},
	})
}

func geminiErrorStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusPaymentRequired, http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "ABORTED"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	default:
		return "INTERNAL"
	}
}

func writeDomainError(w http.ResponseWriter, proto domain.ProtocolType, err error, reqID string) {
	if errors.Is(err, context.Canceled) {
		return
	}
	var limErr *ratelimit.LimitError
	if errors.As(err, &limErr) {
		if limErr.RetryAfterSec > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(limErr.RetryAfterSec))
		}
		writeProtocolError(w, proto, http.StatusTooManyRequests, limErr.Code, limErr.Message, reqID)
		return
	}
	var blocked *egress.BlockedError
	if errors.As(err, &blocked) {
		writeProtocolError(w, proto, blocked.Status, blocked.Code, blocked.Message, reqID)
		return
	}
	var quotaErr *domain.QuotaExceededError
	if errors.As(err, &quotaErr) {
		if quotaErr.LimitingWindow != domain.WindowKindTotal {
			if wait := int(time.Until(quotaErr.ResetsAt).Seconds()); wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(wait))
			}
		}
		w.Header().Set("X-RelayMux-Limiting-Window", quotaErr.LimitingWindow)
		w.Header().Set("X-RelayMux-Quota-Unit", domain.NormalizeQuotaUnit(quotaErr.QuotaUnit))
		w.Header().Set("X-RelayMux-Quota-Remaining", strconv.FormatInt(quotaErr.RemainingMicro, 10))
		w.Header().Set("X-RelayMux-Window-Reset", quotaErr.ResetsAt.UTC().Format(time.RFC3339))
		writeProtocolError(w, proto, http.StatusTooManyRequests, "subscription_quota_exceeded", quotaErr.Error(), reqID)
		return
	}
	var reqValErr *domain.RequestValidationError
	if errors.As(err, &reqValErr) {
		code := reqValErr.Code
		if code == "" {
			code = "invalid_request"
		}
		writeProtocolError(w, proto, http.StatusBadRequest, code, reqValErr.Error(), reqID)
		return
	}

	switch {
	case errors.Is(err, domain.ErrSetupRequired):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "setup_required", "complete initial setup to use this endpoint", reqID)
	case errors.Is(err, domain.ErrUnauthorized):
		writeProtocolError(w, proto, http.StatusUnauthorized, "invalid_api_key", "invalid or missing API key", reqID)
	case errors.Is(err, domain.ErrTOTPRequired):
		writeProtocolError(w, proto, http.StatusUnauthorized, "totp_required", "6-digit TOTP authenticator code is required", reqID)
	case errors.Is(err, domain.ErrInvalidTOTP):
		writeProtocolError(w, proto, http.StatusUnauthorized, "invalid_totp", "invalid TOTP verification code", reqID)
	case errors.Is(err, domain.ErrWebhookSignature):
		writeProtocolError(w, proto, http.StatusUnauthorized, "webhook_signature_invalid", "invalid or expired webhook signature", reqID)
	case errors.Is(err, domain.ErrOutstandingDebt):
		writeProtocolError(w, proto, http.StatusPaymentRequired, "outstanding_debt", "account has unpaid balance debt; please top up to resume", reqID)
	case errors.Is(err, domain.ErrInsufficientBalance):
		writeProtocolError(w, proto, http.StatusPaymentRequired, "insufficient_balance", "insufficient account balance", reqID)
	case errors.Is(err, domain.ErrKeyBudgetExceeded):
		writeProtocolError(w, proto, http.StatusPaymentRequired, "api_key_budget_exceeded", "API key spending cap exceeded", reqID)
	case errors.Is(err, domain.ErrInvalidRedeemCode):
		writeProtocolError(w, proto, http.StatusBadRequest, "invalid_redeem_code", "invalid, expired, or already redeemed code", reqID)
	case errors.Is(err, domain.ErrRedeemRateLimited):
		writeProtocolError(w, proto, http.StatusTooManyRequests, "redeem_rate_limited", "too many redemption attempts; please retry later", reqID)
	case errors.Is(err, domain.ErrContentBlocked):
		writeProtocolError(w, proto, http.StatusBadRequest, "content_blocked", "request or response blocked by content guardrails", reqID)
	case errors.Is(err, domain.ErrOrderAmountMismatch):
		writeProtocolError(w, proto, http.StatusConflict, "order_amount_mismatch", "webhook payment amount or currency does not match order", reqID)
	case errors.Is(err, domain.ErrInvalidSignature):
		writeProtocolError(w, proto, http.StatusForbidden, "invalid_signature", "media signature is invalid or expired", reqID)
	case errors.Is(err, domain.ErrAsyncTaskLimit):
		writeProtocolError(w, proto, http.StatusTooManyRequests, "async_task_limit_exceeded", "active async task limit exceeded", reqID)
	case errors.Is(err, domain.ErrPluginError):
		writeProtocolError(w, proto, http.StatusBadGateway, "plugin_error", err.Error(), reqID)
	case errors.Is(err, domain.ErrMediaUnavailable):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "media_unavailable", "hosted media is temporarily unavailable", reqID)
	case errors.Is(err, domain.ErrRangeNotSatisfiable):
		writeProtocolError(w, proto, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "requested media range is not satisfiable", reqID)
	case errors.Is(err, domain.ErrConcurrencyLimited):
		writeProtocolError(w, proto, http.StatusTooManyRequests, "concurrency_limited", "upstream concurrency limit exceeded", reqID)
	case errors.Is(err, domain.ErrAccountDisabled):
		writeProtocolError(w, proto, http.StatusForbidden, "account_disabled", "account is disabled", reqID)
	case errors.Is(err, domain.ErrIPNotAllowed):
		writeProtocolError(w, proto, http.StatusForbidden, "ip_not_allowed", "request IP is not allowed for this API key", reqID)
	case errors.Is(err, domain.ErrForbidden):
		writeProtocolError(w, proto, http.StatusForbidden, "model_not_allowed", "access to requested resource or model is forbidden", reqID)
	case errors.Is(err, domain.ErrNotFound):
		writeProtocolError(w, proto, http.StatusNotFound, "not_found", err.Error(), reqID)
	case errors.Is(err, domain.ErrLedgerMaintenance):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "ledger_maintenance", "billing is temporarily unavailable", reqID)
	case errors.Is(err, domain.ErrConflict):
		writeProtocolError(w, proto, http.StatusConflict, "conflict", err.Error(), reqID)
	case errors.Is(err, domain.ErrInvalidConfig):
		writeProtocolError(w, proto, http.StatusBadRequest, "invalid_request", err.Error(), reqID)
	case errors.Is(err, domain.ErrUnsupportedProtocol):
		writeProtocolError(w, proto, http.StatusBadRequest, "unsupported_protocol", err.Error(), reqID)
	case errors.Is(err, domain.ErrNoRoutes):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "no_routes_configured", "no enabled upstream routes configured for model", reqID)
	case errors.Is(err, domain.ErrRouteDraining):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "route_draining", "route is draining and not accepting new requests", reqID)
	case errors.Is(err, domain.ErrReferenceIncrease):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "upstream_unavailable", "all upstream routes are temporarily unavailable", reqID)
	case errors.Is(err, domain.ErrComputeDisabled):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "compute_disabled", err.Error(), reqID)
	case errors.Is(err, domain.ErrUnsupportedAction):
		writeProtocolError(w, proto, http.StatusNotImplemented, "unsupported_action", err.Error(), reqID)
	case errors.Is(err, domain.ErrDeploymentNotHealthy):
		writeProtocolError(w, proto, http.StatusConflict, "deployment_not_healthy", err.Error(), reqID)
	case errors.Is(err, domain.ErrReconcileRequired):
		writeProtocolError(w, proto, http.StatusConflict, "reconcile_required", err.Error(), reqID)
	case errors.Is(err, domain.ErrMarginInversion):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "margin_guard_blocked", "all candidate routes blocked by margin protection", reqID)
	case errors.Is(err, domain.ErrEgressBlocked):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "egress_proxy_blocked", err.Error(), reqID)
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		writeProtocolError(w, proto, http.StatusServiceUnavailable, "upstream_unavailable", "all upstream routes are temporarily unavailable", reqID)
	default:
		writeProtocolError(w, proto, http.StatusInternalServerError, "internal_error", "internal gateway error", reqID)
	}
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer func() { _ = r.Body.Close() }()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(dst)
}
