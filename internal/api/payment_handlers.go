package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/store"
)

func WithPaymentInbox(inbox *payment.Inbox) Option {
	return func(opt *serverOptions) { opt.paymentInbox = inbox }
}

// portalOrderView strictly omits internal/provider identifiers to satisfy the white-label JSON firewall.
type portalOrderView struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	PlanID      *string         `json:"plan_id,omitempty"`
	AmountMicro int64           `json:"amount_micro"`
	Currency    domain.Currency `json:"currency"`
	Status      string          `json:"status"`
	CheckoutURL *string         `json:"checkout_url,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	PaidAt      *time.Time      `json:"paid_at,omitempty"`
}

func toPortalOrderView(o domain.PaymentOrder) portalOrderView {
	return portalOrderView{
		ID:          o.ID,
		Kind:        o.Kind,
		PlanID:      o.PlanID,
		AmountMicro: o.AmountMicro,
		Currency:    o.Currency,
		Status:      o.Status,
		CheckoutURL: o.CheckoutURL,
		CreatedAt:   o.CreatedAt,
		PaidAt:      o.PaidAt,
	}
}

func (s *Server) handleCheckoutChannels(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.fullStore.PaymuxSettings(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"currency_units": cfg.CurrencyUnits})
}

func (s *Server) handlePortalCreateOrder(w http.ResponseWriter, r *http.Request) {
	var in payment.CreateOrderInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid order payload", "")
		return
	}
	ctx := r.Context()
	// Match the payment service's normalization before applying the purchase rule.
	if strings.TrimSpace(in.Kind) == "plan" {
		enabled, err := s.portalPlansEnabled(ctx)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if !enabled {
			writeProtocolError(w, "", http.StatusForbidden, "plans_disabled", "subscription plan purchases are disabled", "")
			return
		}
	}
	if strings.HasSuffix(r.URL.Path, "/quote") {
		quote, err := s.payment.QuoteOrder(ctx, sessionUser(ctx).ID, in)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, quote)
		return
	}
	order, err := s.payment.CreateOrder(ctx, sessionUser(ctx).ID, in)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, toPortalOrderView(order))
}

func (s *Server) handlePortalListOrders(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if r.URL.Query().Has("limit") {
		n, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || n < 1 || n > 200 {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "limit must be between 1 and 200", "")
			return
		}
		limit = n
	}
	items, err := s.payment.ListOrders(r.Context(), sessionUser(r.Context()).ID, limit)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	views := make([]portalOrderView, 0, len(items))
	for _, o := range items {
		views = append(views, toPortalOrderView(o))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": views})
}

func (s *Server) handlePaymuxWebhook(w http.ResponseWriter, r *http.Request) {
	if s.paymentInbox != nil {
		servePaymuxWebhook(w, r, s.logger, s.paymentInbox.Receive)
		return
	}
	servePaymuxWebhook(w, r, s.logger, s.payment.HandleWebhook)
}

// PaymentInboxHandler can remain reachable while the gateway ledger is
// offline. It accepts the same signed delivery contract as the gateway.
func PaymentInboxHandler(inbox *payment.Inbox, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/payments/paymux/webhook", func(w http.ResponseWriter, r *http.Request) {
		servePaymuxWebhook(w, r, logger, inbox.Receive)
	})
	return mux
}

func servePaymuxWebhook(w http.ResponseWriter, r *http.Request, logger *slog.Logger,
	receive func(context.Context, string, string, string, []byte) (store.WebhookResult, error),
) {
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	_ = r.Body.Close()
	if err != nil || len(rawBody) == 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "webhook body is required", "")
		return
	}
	res, err := receive(
		r.Context(),
		r.Header.Get(payment.HeaderEventID),
		r.Header.Get(payment.HeaderTimestamp),
		r.Header.Get(payment.HeaderSignature),
		rawBody,
	)
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			logger.Warn("payment event conflict")
		}
		if errors.Is(err, domain.ErrPaymentReview) {
			writeProtocolError(w, "", http.StatusConflict, "payment_review", "payment requires reconciliation", "")
			return
		}
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}
