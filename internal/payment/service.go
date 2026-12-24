package payment

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	HeaderEventID       = "X-Paymux-Event-Id"
	HeaderTimestamp     = "X-Paymux-Timestamp"
	HeaderSignature     = "X-Paymux-Signature"
	MaxWebhookClockSkew = 300 * time.Second
)

// CheckoutRequest is sent from RelayMux to external paymux V1 POST /v1/checkouts.
type CheckoutRequest struct {
	OrderID     string          `json:"order_id"`
	AmountMicro int64           `json:"amount_micro"`
	Currency    domain.Currency `json:"currency"`
	Subject     string          `json:"subject"`
	ReturnURL   string          `json:"return_url"`
}

// CheckoutResponse is returned by paymux V1 POST /v1/checkouts.
type CheckoutResponse struct {
	CheckoutURL string `json:"checkout_url"`
	ProviderRef string `json:"provider_ref"`
}

// Adapter abstracts hosted checkout creation (concrete payment SDKs live strictly in private paymux).
type Adapter interface {
	CreateCheckout(ctx context.Context, cfg domain.PaymuxSettings, req CheckoutRequest) (CheckoutResponse, error)
}

// PaymuxAdapter invokes the external paymux service over isolated egress with HMAC-SHA256 signing.
type PaymuxAdapter struct {
	egress *egress.Pool
	nowFn  func() time.Time
}

func NewPaymuxAdapter(pool *egress.Pool) *PaymuxAdapter {
	return &PaymuxAdapter{egress: pool, nowFn: time.Now}
}

func (a *PaymuxAdapter) CreateCheckout(ctx context.Context, cfg domain.PaymuxSettings, req CheckoutRequest) (CheckoutResponse, error) {
	if !cfg.Enabled || strings.TrimSpace(cfg.Endpoint) == "" || strings.TrimSpace(cfg.Secret) == "" {
		return CheckoutResponse{}, fmt.Errorf("%w: paymux payment gateway is not configured", domain.ErrInvalidConfig)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return CheckoutResponse{}, err
	}
	ts := strconv.FormatInt(a.nowFn().UTC().Unix(), 10)
	sig := SignPayload(cfg.Secret, ts, raw)

	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(cfg.Endpoint, "/")+"/v1/checkouts", bytes.NewReader(raw))
	if err != nil {
		return CheckoutResponse{}, fmt.Errorf("%w: invalid paymux url", domain.ErrInvalidConfig)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(HeaderTimestamp, ts)
	httpReq.Header.Set(HeaderSignature, sig)

	resp, err := a.egress.Do(httpReq, egress.RequestOptions{
		Mode:         domain.EgressDirect,
		ExtraSecrets: []string{cfg.Secret},
	})
	if err != nil {
		return CheckoutResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return CheckoutResponse{}, fmt.Errorf("%w: read paymux response", domain.ErrUpstreamUnavailable)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return CheckoutResponse{}, fmt.Errorf("%w: paymux checkout failed with HTTP %d", domain.ErrUpstreamUnavailable, resp.StatusCode)
	}
	var out CheckoutResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return CheckoutResponse{}, fmt.Errorf("%w: invalid paymux response json", domain.ErrUpstreamUnavailable)
	}
	u, err := url.Parse(strings.TrimSpace(out.CheckoutURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return CheckoutResponse{}, fmt.Errorf("%w: invalid checkout_url returned by paymux", domain.ErrUpstreamUnavailable)
	}
	return out, nil
}

// SignPayload returns "v1=<hex(HMAC-SHA256(secret, ts + '.' + rawBody))>".
func SignPayload(secret, timestamp string, rawBody []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(rawBody)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature checks timestamp freshness (|now - ts| <= 300s) and HMAC-SHA256 in constant time.
func VerifySignature(secret, timestampHeader, sigHeader string, rawBody []byte, now time.Time) error {
	secret = strings.TrimSpace(secret)
	tsStr := strings.TrimSpace(timestampHeader)
	sig := strings.TrimSpace(sigHeader)
	if secret == "" || tsStr == "" || !strings.HasPrefix(sig, "v1=") {
		return domain.ErrWebhookSignature
	}
	tsSec, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil || tsSec <= 0 {
		return domain.ErrWebhookSignature
	}
	diff := now.UTC().Sub(time.Unix(tsSec, 0).UTC())
	if diff < 0 {
		diff = -diff
	}
	if diff > MaxWebhookClockSkew {
		return domain.ErrWebhookSignature
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(sig, "v1="))
	if err != nil || len(provided) != sha256.Size {
		return domain.ErrWebhookSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(tsStr))
	mac.Write([]byte("."))
	mac.Write(rawBody)
	expected := mac.Sum(nil)
	if !hmac.Equal(provided, expected) {
		return domain.ErrWebhookSignature
	}
	return nil
}

// CreateOrderInput specifies a portal topup or plan checkout request.
type CreateOrderInput struct {
	QuoteID     string          `json:"quote_id,omitempty"`
	Currency    domain.Currency `json:"currency,omitempty"`
	AmountExact string          `json:"amount_micro_exact,omitempty"`
	Kind        string          `json:"kind"`
	AmountMicro int64           `json:"amount_micro,omitempty"`
	PlanID      string          `json:"plan_id,omitempty"`
	ReturnURL   string          `json:"return_url,omitempty"`
}

// Service coordinates order creation and signed paymux webhook ingestion.
type Service struct {
	store   *store.Store
	adapter Adapter
	nowFn   func() time.Time
}

func NewService(st *store.Store, adapter Adapter) *Service {
	return &Service{store: st, adapter: adapter, nowFn: time.Now}
}

func (s *Service) CreateOrder(ctx context.Context, userID string, in CreateOrderInput) (domain.PaymentOrder, error) {
	if in.QuoteID != "" {
		return s.confirmOrder(ctx, userID, in)
	}
	if in.Currency != "" || in.AmountExact != "" {
		return domain.PaymentOrder{}, domain.ErrInvalidConfig
	}
	commerceCfg, err := s.store.CommerceSettings(ctx)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	if !commerceCfg.BaseCurrency.Valid() {
		return domain.PaymentOrder{}, fmt.Errorf("%w: ledger base currency is not configured", domain.ErrInvalidConfig)
	}
	payCfg, err := s.store.PaymuxSettings(ctx, true)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	if !payCfg.Enabled {
		return domain.PaymentOrder{}, fmt.Errorf("%w: online payments are currently disabled", domain.ErrInvalidConfig)
	}

	epoch, err := s.store.LedgerCurrency(ctx)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	if epoch.Generation > 1 || len(payCfg.CurrencyUnits) > 0 {
		return domain.PaymentOrder{}, domain.ErrConflict
	}
	order := domain.PaymentOrder{
		UserID:   userID,
		Kind:     strings.TrimSpace(in.Kind),
		Currency: commerceCfg.BaseCurrency,
	}
	var subject string
	switch order.Kind {
	case "topup":
		if in.AmountMicro <= 0 {
			return domain.PaymentOrder{}, fmt.Errorf("%w: positive amount_micro required for topup", domain.ErrInvalidConfig)
		}
		order.AmountMicro = in.AmountMicro
		subject = "Account Wallet Top-up"
	case "plan":
		plan, err := s.store.GetLatestPlan(ctx, strings.TrimSpace(in.PlanID))
		if err != nil {
			return domain.PaymentOrder{}, err
		}
		if !plan.Enabled || plan.PriceMicro <= 0 {
			return domain.PaymentOrder{}, fmt.Errorf("%w: plan is unavailable for checkout", domain.ErrInvalidConfig)
		}
		planID := plan.ID
		planRev := plan.Revision
		order.PlanID = &planID
		order.PlanRevision = &planRev
		order.AmountMicro = plan.PriceMicro
		subject = "Subscription: " + plan.Name
	default:
		return domain.PaymentOrder{}, fmt.Errorf("%w: kind must be topup or plan", domain.ErrInvalidConfig)
	}

	created, err := s.store.CreatePaymentOrder(ctx, order)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	return s.checkout(ctx, payCfg, created, subject, in.ReturnURL)
}

func (s *Service) checkout(ctx context.Context, payCfg domain.PaymuxSettings, created domain.PaymentOrder, subject, returnURL string) (domain.PaymentOrder, error) {
	chk, err := s.adapter.CreateCheckout(ctx, payCfg, CheckoutRequest{
		OrderID:     created.ID,
		AmountMicro: created.AmountMicro,
		Currency:    created.Currency,
		Subject:     subject,
		ReturnURL:   strings.TrimSpace(returnURL),
	})
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	return s.store.SetPaymentOrderCheckout(ctx, created.ID, chk.ProviderRef, chk.CheckoutURL)
}

func (s *Service) ListOrders(ctx context.Context, userID string, limit int) ([]domain.PaymentOrder, error) {
	return s.store.ListPaymentOrders(ctx, userID, limit)
}

func (s *Service) HandleWebhook(ctx context.Context, eventIDHeader, tsHeader, sigHeader string, rawBody []byte) (store.WebhookResult, error) {
	payCfg, err := s.store.PaymuxSettings(ctx, true)
	if err != nil {
		return store.WebhookResult{}, err
	}
	if err := VerifySignature(payCfg.Secret, tsHeader, sigHeader, rawBody, s.nowFn().UTC()); err != nil {
		return store.WebhookResult{}, err
	}
	payload, digest, err := decodePaymentWebhook(eventIDHeader, rawBody)
	if err != nil {
		return store.WebhookResult{}, err
	}
	return s.store.ApplyPaymentWebhook(ctx, payload, digest)
}

func decodePaymentWebhook(eventIDHeader string, rawBody []byte) (domain.PaymentWebhookPayload, string, error) {
	var payload domain.PaymentWebhookPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return payload, "", fmt.Errorf("%w: invalid webhook payload", domain.ErrInvalidConfig)
	}
	headerID := strings.TrimSpace(eventIDHeader)
	if payload.EventID == "" {
		payload.EventID = headerID
	}
	if payload.EventID == "" || (headerID != "" && payload.EventID != headerID) || strings.TrimSpace(payload.OrderID) == "" {
		return payload, "", fmt.Errorf("%w: matching event_id and order_id required", domain.ErrInvalidConfig)
	}
	sum := sha256.Sum256(rawBody)
	return payload, hex.EncodeToString(sum[:]), nil
}
