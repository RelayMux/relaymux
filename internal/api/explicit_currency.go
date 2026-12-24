package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type explicitMoney struct {
	Micro    int64           `json:"micro,string"`
	Currency domain.Currency `json:"currency"`
}

func (s *Server) handleDataUsageV2(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	requestID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(ctx, r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	limit := 50
	if r.URL.Query().Has("limit") {
		n, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || n < 1 || n > 200 {
			writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrInvalidConfig, requestID)
			return
		}
		limit = n
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	bal, err := s.ledger.BalanceSummary(ctx, ac.User.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	rows, err := s.fullStore.ListUsageRecords(ctx, ac.User.ID, limit)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	type item struct {
		RequestID string        `json:"request_id"`
		Model     string        `json:"model"`
		CreatedAt time.Time     `json:"created_at"`
		Charge    explicitMoney `json:"charge"`
		Wallet    explicitMoney `json:"wallet_debit"`
		Debt      explicitMoney `json:"debt"`
		Allowance explicitMoney `json:"allowance"`
		Funding   string        `json:"funding_source"`
		Status    int           `json:"status_code"`
	}
	data := make([]item, 0, len(rows))
	money := func(micro int64) explicitMoney { return explicitMoney{Micro: micro, Currency: cfg.BaseCurrency} }
	for _, row := range rows {
		data = append(data, item{RequestID: row.RequestID, Model: row.ModelID, CreatedAt: row.CreatedAt,
			Charge: money(row.ChargeMicro), Wallet: money(row.WalletDebitMicro), Debt: money(row.DebtMicro),
			Allowance: money(row.AllowanceMicro), Funding: row.FundingSource, Status: row.StatusCode})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-RelayMux-Request-Id", requestID)
	writeJSON(w, http.StatusOK, map[string]any{
		"balance": money(bal.BalanceMicro), "held": money(bal.HeldMicro), "debt": money(bal.DebtMicro), "records": data,
	})
}

func (s *Server) handleDisplayCurrency(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.fullStore.CommerceSettings(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	fx, err := s.fullStore.LatestFX(r.Context())
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}
	out := map[string]any{"currency": cfg.BaseCurrency}
	if fx.ID != "" {
		out["fx"] = map[string]any{"rate_ppm": strconv.FormatInt(fx.RatePPM, 10), "quoted_at": fx.QuotedAt, "stale": fx.Stale(time.Now().UTC())}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePaymentCurrencyReport(w http.ResponseWriter, r *http.Request) {
	days := 30
	if r.URL.Query().Has("days") {
		n, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil || n < 1 || n > 365 {
			writeDomainError(w, "", domain.ErrInvalidConfig, "")
			return
		}
		days = n
	}
	totals, err := s.fullStore.PaymentCurrencyTotals(r.Context(), time.Now().UTC().AddDate(0, 0, -days))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, totals)
}
