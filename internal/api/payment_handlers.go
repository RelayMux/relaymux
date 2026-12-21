package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/payment"
)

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
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	_ = r.Body.Close()
	if err != nil || len(rawBody) == 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "webhook body is required", "")
		return
	}
	res, err := s.payment.HandleWebhook(
		r.Context(),
		r.Header.Get(payment.HeaderEventID),
		r.Header.Get(payment.HeaderTimestamp),
		r.Header.Get(payment.HeaderSignature),
		rawBody,
	)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}
