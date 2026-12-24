package api

import (
	"errors"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

func (s *Server) handleAdminMarginAnalytics(w http.ResponseWriter, r *http.Request) {
	days := 30
	if r.URL.Query().Has("days") {
		n, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil || n < 1 || n > 365 {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "days must be between 1 and 365", "")
			return
		}
		days = n
	}

	ctx := r.Context()
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	fx, err := s.fullStore.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}

	now := time.Now().UTC()
	since := now.AddDate(0, 0, -(days - 1)).Truncate(24 * time.Hour)
	epoch, err := s.fullStore.LedgerCurrency(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	monthly, err := s.fullStore.MonthlyCharges(ctx, since, now)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	linked, err := s.fullStore.MonthlyContractRoutes(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}

	usageRows, err := s.fullStore.ListAnalyticsUsage(ctx, since)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	attemptRows, err := s.fullStore.ListAnalyticsAttempts(ctx, since)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	planOrders, err := s.fullStore.ListPaidPlanOrders(ctx, since)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	providers, err := s.fullStore.ListProviders(ctx, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	models, err := s.fullStore.ListModels(ctx, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}

	// Build daily series skeleton covering all requested days.
	dailyIdx := make(map[string]int, days)
	daily := make([]domain.MarginDailyPoint, 0, days)
	for i := 0; i < days; i++ {
		d := since.AddDate(0, 0, i).Format(time.DateOnly)
		dailyIdx[d] = len(daily)
		daily = append(daily, domain.MarginDailyPoint{Date: d})
	}

	type providerAgg struct {
		name             string
		costMode         string
		requests         int64
		revenueMicro     int64
		meteredCostMicro int64
		monthlyFeeMicro  int64
		unknownCount     int64
		hasMonthly       bool
	}
	byProvider := make(map[string]*providerAgg, len(providers))
	for _, p := range providers {
		byProvider[p.ID] = &providerAgg{name: p.Name, costMode: "Metered"}
	}
	getProv := func(id string) *providerAgg {
		if a, ok := byProvider[id]; ok {
			return a
		}
		a := &providerAgg{name: id, costMode: "Metered"}
		byProvider[id] = a
		return a
	}

	var (
		paygRev          int64
		subRev           int64
		meteredCost      int64
		monthlyCost      int64
		unknownAttempts  int64
		marginBlockCount int64
	)

	totals := map[domain.Currency]*domain.CurrencyMargin{}
	bucket := func(currency domain.Currency) *domain.CurrencyMargin {
		if totals[currency] == nil {
			totals[currency] = &domain.CurrencyMargin{Currency: currency}
		}
		return totals[currency]
	}
	for _, u := range usageRows {
		currency, err := epoch.EventCurrency(u.LedgerGeneration)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if u.FundingSource != "subscription" {
			bucket(currency).Revenue += u.WalletDebitMicro + u.DebtMicro
		}
		if u.LedgerGeneration != epoch.Generation {
			continue
		}
		if u.ErrorCode == "margin_guard_blocked" {
			marginBlockCount++
		}
		// Only PAYG settled charges count as usage revenue; plan work consumes allowance.
		var rev int64
		if u.FundingSource != "subscription" {
			rev = u.WalletDebitMicro + u.DebtMicro
			paygRev += rev
		}
		if u.ProviderID != "" {
			pa := getProv(u.ProviderID)
			pa.requests++
			pa.revenueMicro += rev
		}
		if idx, ok := dailyIdx[u.CreatedAt.UTC().Format(time.DateOnly)]; ok {
			daily[idx].Requests++
			daily[idx].RevenueMicro += rev
		}
	}

	planCurrency := cfg.BaseCurrency
	if !planCurrency.Valid() && len(planOrders) > 0 {
		planCurrency = planOrders[0].Currency
		for _, po := range planOrders {
			if po.Currency != planCurrency {
				planCurrency = ""
				break
			}
		}
	}
	for _, po := range planOrders {
		bucket(po.Currency).Revenue += po.AmountMicro
		if po.Currency != planCurrency {
			continue
		}
		subRev += po.AmountMicro
		if idx, ok := dailyIdx[po.PaidAt.UTC().Format(time.DateOnly)]; ok {
			daily[idx].RevenueMicro += po.AmountMicro
		}
	}

	for _, a := range attemptRows {
		currency, err := epoch.EventCurrency(a.LedgerGeneration)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if a.Status == "settled" {
			bucket(currency).Cost += a.CostMicro
		}
		if a.Status == "unknown" {
			bucket(currency).Unknown++
		}
		if a.LedgerGeneration != epoch.Generation {
			continue
		}
		pa := getProv(a.ProviderID)
		switch a.Status {
		case "settled":
			meteredCost += a.CostMicro
			pa.meteredCostMicro += a.CostMicro
			if idx, ok := dailyIdx[a.CreatedAt.UTC().Format(time.DateOnly)]; ok {
				daily[idx].CostMicro += a.CostMicro
			}
		case "unknown":
			unknownAttempts++
			pa.unknownCount++
		}
	}

	// Inspect routes once for monthly contract fixed fees, cost mix modes, and margin alerts.
	mixBuckets := map[string]int64{}
	for _, charge := range monthly {
		bucket(charge.Currency).Cost += charge.AmountMicro
		if charge.Currency != epoch.Currency {
			continue
		}
		pa := getProv(charge.ProviderID)
		pa.costMode, pa.hasMonthly = "Fixed Monthly", true
		pa.monthlyFeeMicro += charge.AmountMicro
		monthlyCost += charge.AmountMicro
		mixBuckets["Fixed Monthly"] += charge.AmountMicro
		if idx, ok := dailyIdx[charge.At.Format(time.DateOnly)]; ok {
			daily[idx].CostMicro += charge.AmountMicro
		}
	}
	alerts := []domain.MarginRouteAlert{}
	for _, m := range models {
		retail, retailErr := pricing.Retail(m)
		routes, err := s.fullStore.ListRoutesForModel(ctx, m.ID, false)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		for _, rp := range routes {
			r := rp.Route
			if !r.Enabled {
				continue
			}
			pa := getProv(r.ProviderID)
			if cfg.BaseCurrency.Valid() && r.CostSpecJSON != "{}" {
				purchase, pErr := pricing.Procurement(r.CostSpecJSON, cfg.BaseCurrency, fx)
				if pErr != nil {
					alerts = append(alerts, domain.MarginRouteAlert{
						ModelID:            m.ID,
						RouteID:            r.ID,
						ProviderName:       rp.Provider.Name,
						Status:             "cost_unknown",
						AllowLossyFailover: r.AllowLossyFailover,
					})
					continue
				}
				switch {
				case purchase.MonthlyMicro > 0:
					pa.costMode = "Fixed Monthly"
					pa.hasMonthly = true
					if !linked[r.ID] {
						pa.unknownCount++
						alerts = append(alerts, domain.MarginRouteAlert{ModelID: m.ID, RouteID: r.ID,
							ProviderName: rp.Provider.Name, Status: "cost_unknown"})
					}
				case purchase.BundlePoints > 0:
					pa.costMode = "Supplier Points"
				case purchase.Currency != cfg.BaseCurrency:
					pa.costMode = "FX " + string(purchase.Currency)
				default:
					pa.costMode = string(purchase.Currency) + " Direct"
				}
				if retailErr == nil {
					if gErr := purchase.Guard(retail, cfg.MarginFloorBPS); errors.Is(gErr, domain.ErrMarginInversion) {
						status := "margin_inversion"
						if r.AllowLossyFailover {
							status = "lossy_override"
						}
						alerts = append(alerts, domain.MarginRouteAlert{
							ModelID:            m.ID,
							RouteID:            r.ID,
							ProviderName:       rp.Provider.Name,
							Status:             status,
							AllowLossyFailover: r.AllowLossyFailover,
						})
					}
				}
			} else if r.CostSpecJSON == "{}" {
				alerts = append(alerts, domain.MarginRouteAlert{
					ModelID:            m.ID,
					RouteID:            r.ID,
					ProviderName:       rp.Provider.Name,
					Status:             "cost_unknown",
					AllowLossyFailover: r.AllowLossyFailover,
				})
			}
		}
	}

	provRows := make([]domain.ProviderSettlementRow, 0, len(byProvider))
	for id, pa := range byProvider {
		totalCost := pa.meteredCostMicro + pa.monthlyFeeMicro
		if pa.meteredCostMicro > 0 {
			mixBuckets[pa.costMode] += pa.meteredCostMicro
		}
		if pa.requests == 0 && totalCost == 0 && pa.unknownCount == 0 {
			continue
		}
		marginBPS := computeMarginBPS(pa.revenueMicro, totalCost)
		var roiBPS *int64
		if pa.hasMonthly && pa.monthlyFeeMicro > 0 {
			v := computeRatioBPS(pa.revenueMicro, pa.monthlyFeeMicro)
			roiBPS = &v
		}
		status := "healthy"
		if pa.unknownCount > 0 || (pa.revenueMicro > 0 && marginBPS < cfg.MarginFloorBPS) || totalCost > pa.revenueMicro {
			status = "watch"
		}
		provRows = append(provRows, domain.ProviderSettlementRow{
			ProviderID:       id,
			ProviderName:     pa.name,
			CostMode:         pa.costMode,
			Requests:         pa.requests,
			RevenueMicro:     pa.revenueMicro,
			MeteredCostMicro: pa.meteredCostMicro,
			MonthlyFeeMicro:  pa.monthlyFeeMicro,
			TotalCostMicro:   totalCost,
			UnknownCostCount: pa.unknownCount,
			MarginBPS:        marginBPS,
			ROIBPS:           roiBPS,
			Status:           status,
		})
	}
	sort.Slice(provRows, func(i, j int) bool {
		if provRows[i].TotalCostMicro != provRows[j].TotalCostMicro {
			return provRows[i].TotalCostMicro > provRows[j].TotalCostMicro
		}
		return provRows[i].ProviderName < provRows[j].ProviderName
	})

	grossRev := paygRev + subRev
	totalCost := meteredCost + monthlyCost
	mix := buildCostMix(mixBuckets, totalCost)

	byCurrency := []domain.CurrencyMargin{}
	for _, currency := range []domain.Currency{domain.CNY, domain.USD} {
		if total := totals[currency]; total != nil {
			total.Profit = total.Revenue - total.Cost
			byCurrency = append(byCurrency, *total)
		}
	}
	writeJSON(w, http.StatusOK, domain.MarginAnalytics{
		ByCurrency:               byCurrency,
		Days:                     days,
		BaseCurrency:             cfg.BaseCurrency,
		MarginFloorBPS:           cfg.MarginFloorBPS,
		GrossRevenueMicro:        grossRev,
		PaygRevenueMicro:         paygRev,
		SubscriptionRevenueMicro: subRev,
		UpstreamCostMicro:        totalCost,
		MeteredCostMicro:         meteredCost,
		MonthlyContractCostMicro: monthlyCost,
		NetProfitMicro:           grossRev - totalCost,
		BlendedMarginBPS:         computeMarginBPS(grossRev, totalCost),
		UnknownCostAttempts:      unknownAttempts,
		MarginGuardBlocks:        marginBlockCount,
		Daily:                    daily,
		Providers:                provRows,
		CostMix:                  mix,
		Alerts:                   alerts,
	})
}

func computeMarginBPS(revenue, cost int64) int64 {
	if revenue <= 0 {
		return 0
	}
	diff := revenue - cost
	v := new(big.Int).Mul(big.NewInt(diff), big.NewInt(10_000))
	v.Quo(v, big.NewInt(revenue))
	return v.Int64()
}

func computeRatioBPS(num, den int64) int64 {
	if den <= 0 {
		return 0
	}
	v := new(big.Int).Mul(big.NewInt(num), big.NewInt(10_000))
	v.Quo(v, big.NewInt(den))
	return v.Int64()
}

func buildCostMix(buckets map[string]int64, total int64) []domain.CostMixBucket {
	out := make([]domain.CostMixBucket, 0, len(buckets))
	for label, cost := range buckets {
		if cost <= 0 {
			continue
		}
		pct := 0
		if total > 0 {
			pct = int(new(big.Int).Quo(new(big.Int).Mul(big.NewInt(cost), big.NewInt(100)), big.NewInt(total)).Int64())
		}
		out = append(out, domain.CostMixBucket{Label: label, CostMicro: cost, Pct: pct})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CostMicro != out[j].CostMicro {
			return out[i].CostMicro > out[j].CostMicro
		}
		return out[i].Label < out[j].Label
	})
	return out
}
