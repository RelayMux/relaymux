package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func ledgerMutation(r *http.Request) bool {
	if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodPatch {
		return false
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	switch path {
	case "portal/orders/quote", "portal/orders", "portal/redeem", "portal/keys", "admin/keys", "admin/models", "admin/plans", "admin/redeem-batches":
		return true
	}
	if strings.HasSuffix(path, "/adjust") && strings.HasPrefix(path, "admin/users/") {
		return true
	}
	if strings.HasPrefix(path, "admin/models/") {
		return !strings.HasSuffix(path, "/simulate") && !strings.HasSuffix(path, "/reference-simulation")
	}
	for _, prefix := range []string{"portal/keys/", "admin/keys/", "admin/routes/", "admin/plans/"} {
		if strings.HasPrefix(path, prefix) && !strings.HasSuffix(path, "/status") {
			return true
		}
	}
	return false
}

func ledgerWriteContext(ctx context.Context, r *http.Request) (context.Context, error) {
	if !ledgerMutation(r) {
		return ctx, nil
	}
	raw := r.Header.Get("X-RelayMux-Ledger-Generation")
	currency := domain.Currency(r.Header.Get("X-RelayMux-Ledger-Currency"))
	if raw == "" && currency == "" {
		return store.WithLedgerExpectation(ctx, 0, ""), nil
	}
	generation, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || generation <= 0 || !currency.Valid() || strconv.FormatInt(generation, 10) != raw {
		return ctx, domain.ErrInvalidConfig
	}
	return store.WithLedgerExpectation(ctx, generation, currency), nil
}
