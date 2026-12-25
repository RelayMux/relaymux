package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type explicitMoney struct {
	Micro    int64           `json:"micro,string"`
	Currency domain.Currency `json:"currency"`
}

type explicitUsageItem struct {
	Generation        int64         `json:"generation,string"`
	RequestID         string        `json:"request_id"`
	Model             string        `json:"model"`
	CreatedAt         time.Time     `json:"created_at"`
	InputTokens       int64         `json:"input_tokens"`
	OutputTokens      int64         `json:"output_tokens"`
	CachedInputTokens int64         `json:"cached_input_tokens"`
	CacheWriteTokens  int64         `json:"cache_write_tokens"`
	ReasoningTokens   int64         `json:"reasoning_tokens"`
	Charge            explicitMoney `json:"charge"`
	Wallet            explicitMoney `json:"wallet_debit"`
	Debt              explicitMoney `json:"debt"`
	Allowance         explicitMoney `json:"allowance"`
	FundingSource     string        `json:"funding_source"`
	StatusCode        int           `json:"status_code"`
	ErrorCode         string        `json:"error_code"`
}

func buildExplicitUsageItem(epoch store.LedgerCurrency, row domain.UsageRecord) (explicitUsageItem, error) {
	currency, err := epoch.EventCurrency(row.LedgerGeneration)
	if err != nil {
		return explicitUsageItem{}, err
	}
	if !currency.Valid() {
		return explicitUsageItem{}, fmt.Errorf("%w: usage currency is unavailable", domain.ErrConflict)
	}
	return explicitUsageItem{
		Generation: row.LedgerGeneration, RequestID: row.RequestID, Model: row.ModelID, CreatedAt: row.CreatedAt,
		InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CachedInputTokens: row.CachedInputTokens,
		CacheWriteTokens: row.CacheWriteTokens, ReasoningTokens: row.ReasoningTokens,
		Charge: explicitMoney{row.ChargeMicro, currency}, Wallet: explicitMoney{row.WalletDebitMicro, currency},
		Debt: explicitMoney{row.DebtMicro, currency}, Allowance: explicitMoney{row.AllowanceMicro, currency},
		FundingSource: row.FundingSource, StatusCode: row.StatusCode, ErrorCode: row.ErrorCode,
	}, nil
}

func (s *Server) lookupUsageV2(ctx context.Context, userID, reqID string) (explicitUsageItem, store.LedgerCurrency, error) {
	if strings.TrimSpace(reqID) == "" {
		return explicitUsageItem{}, store.LedgerCurrency{}, fmt.Errorf("%w: request_id is required", domain.ErrInvalidConfig)
	}
	row, err := s.fullStore.GetUsageRecordByRequestID(ctx, userID, reqID)
	if err != nil {
		return explicitUsageItem{}, store.LedgerCurrency{}, err
	}
	epoch, err := s.fullStore.LedgerCurrency(ctx)
	if err != nil {
		return explicitUsageItem{}, store.LedgerCurrency{}, err
	}
	item, err := buildExplicitUsageItem(epoch, row)
	return item, epoch, err
}

func (s *Server) handleDataUsageV2(w http.ResponseWriter, r *http.Request) {
	s.writeUsageV2(w, r, false)
}

func (s *Server) handleDataUsageByRequestIDV2(w http.ResponseWriter, r *http.Request) {
	s.writeUsageV2(w, r, true)
}

func (s *Server) writeUsageV2(w http.ResponseWriter, r *http.Request, detail bool) {
	ctx := r.Context()
	requestID := newRequestID()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-RelayMux-Request-Id", requestID)
	fail := func(err error) { writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID) }

	ac, err := s.auth.AuthenticateAPIKey(ctx, r)
	if err != nil {
		fail(err)
		return
	}
	id, lookup, limit := r.PathValue("request_id"), detail, 50
	if !detail {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			fail(fmt.Errorf("%w: malformed query parameters", domain.ErrInvalidConfig))
			return
		}
		if query.Has("limit") {
			limit, err = strconv.Atoi(query.Get("limit"))
			if err != nil || limit < 1 || limit > 200 {
				fail(fmt.Errorf("%w: limit must be between 1 and 200", domain.ErrInvalidConfig))
				return
			}
		}
		if ids, ok := query["request_id"]; ok {
			if len(ids) != 1 {
				fail(fmt.Errorf("%w: request_id must occur once", domain.ErrInvalidConfig))
				return
			}
			id, lookup = ids[0], true
		}
	}

	var epoch store.LedgerCurrency
	var data []explicitUsageItem
	if lookup {
		item, current, err := s.lookupUsageV2(ctx, ac.User.ID, id)
		if err != nil {
			fail(err)
			return
		}
		if detail {
			writeJSON(w, http.StatusOK, item)
			return
		}
		epoch, data = current, []explicitUsageItem{item}
	} else {
		rows, err := s.fullStore.ListUsageRecords(ctx, ac.User.ID, limit)
		if err != nil {
			fail(err)
			return
		}
		epoch, err = s.fullStore.LedgerCurrency(ctx)
		if err != nil {
			fail(err)
			return
		}
		data = make([]explicitUsageItem, 0, len(rows))
		for _, row := range rows {
			item, err := buildExplicitUsageItem(epoch, row)
			if err != nil {
				fail(err)
				return
			}
			data = append(data, item)
		}
	}

	bal, err := s.ledger.BalanceSummary(ctx, ac.User.ID)
	if err != nil {
		fail(err)
		return
	}
	current, err := s.fullStore.LedgerCurrency(ctx)
	if err != nil {
		fail(err)
		return
	}
	if current.Generation != epoch.Generation || current.Currency != epoch.Currency {
		fail(fmt.Errorf("%w: ledger currency changed during the balance read; retry the request", domain.ErrConflict))
		return
	}
	money := func(micro int64) explicitMoney { return explicitMoney{Micro: micro, Currency: epoch.Currency} }
	writeJSON(w, http.StatusOK, map[string]any{
		"generation": strconv.FormatInt(epoch.Generation, 10),
		"balance":    money(bal.BalanceMicro), "held": money(bal.HeldMicro), "debt": money(bal.DebtMicro), "records": data,
	})
}

func (s *Server) handleConversionReceipts(w http.ResponseWriter, r *http.Request) {
	epoch, receipts, err := s.fullStore.UserConversionReceipts(r.Context(), sessionUser(r.Context()).ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ledger": epoch, "receipts": receipts})
}

func (s *Server) handleDisplayCurrency(w http.ResponseWriter, r *http.Request) {
	epoch, err := s.fullStore.LedgerCurrency(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	fx, err := s.fullStore.LatestFX(r.Context())
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}
	out := map[string]any{"currency": epoch.Currency, "generation": strconv.FormatInt(epoch.Generation, 10)}
	if fx.ID != "" {
		out["fx"] = map[string]any{"rate_ppm": strconv.FormatInt(fx.RatePPM, 10), "source": fx.Source, "quoted_at": fx.QuotedAt, "stale": fx.Stale(time.Now().UTC())}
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
