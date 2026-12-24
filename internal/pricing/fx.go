// Package pricing evaluates supplier prices against the ledger denomination.
package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

const (
	primaryFX    = "https://api.frankfurter.dev/v2/rate/USD/CNY?providers=ECB"
	secondaryFX  = "https://open.er-api.com/v6/latest/USD"
	SyncInterval = 6 * time.Hour
)

type FXStore interface {
	RecordFX(context.Context, domain.Actor, domain.FXQuote) (domain.FXQuote, error)
	LatestFX(context.Context) (domain.FXQuote, error)
	CommerceSettings(context.Context) (domain.CommerceSettings, error)
}

type FXClient interface {
	Do(*http.Request, egress.RequestOptions) (*http.Response, error)
}

type FXService struct {
	store  FXStore
	client FXClient
	logger *slog.Logger
	now    func() time.Time
}

func NewFXService(st FXStore, client FXClient, logger *slog.Logger) *FXService {
	return &FXService{store: st, client: client, logger: logger, now: time.Now}
}

// ConvertLine rounds once, after applying the quote basis and any FX conversion.
// Use integer intermediates of sufficient width even for MaxInt64-sized amounts.
func ConvertLine(quantity, priceMicro, basis int64, source, base domain.Currency, ratePPM int64) (int64, error) {
	ratio, err := exchange(source, base, ratePPM)
	if err != nil {
		return 0, err
	}
	return ratio.amount(quantity, priceMicro, basis)
}

type fxRatio struct{ num, den, points, bundle, multiplierPPM int64 }

func (r fxRatio) scale(num, den *big.Int) {
	if r.num != r.den {
		num.Mul(num, big.NewInt(r.num))
		den.Mul(den, big.NewInt(r.den))
	}
	if r.points != 0 {
		num.Mul(num, big.NewInt(r.bundle))
		den.Mul(den, big.NewInt(r.points))
		den.Mul(den, big.NewInt(domain.MicroScale))
	}
	if r.multiplierPPM != 0 && r.multiplierPPM != domain.MicroScale {
		num.Mul(num, big.NewInt(r.multiplierPPM))
		den.Mul(den, big.NewInt(domain.MicroScale))
	}
}

func exchange(source, base domain.Currency, ratePPM int64) (fxRatio, error) {
	if !base.Valid() || !source.Valid() {
		return fxRatio{}, invalid("invalid currency")
	}
	if source == base {
		return fxRatio{num: 1, den: 1}, nil
	}
	if ratePPM < domain.FXMinPPM || ratePPM > domain.FXMaxPPM {
		return fxRatio{}, invalid("USD/CNY quote required")
	}
	if source == domain.CNY {
		return fxRatio{num: domain.FXScale, den: ratePPM}, nil
	}
	return fxRatio{num: ratePPM, den: domain.FXScale}, nil
}

func (r fxRatio) amount(quantity, priceMicro, basis int64) (int64, error) {
	if quantity < 0 || priceMicro < 0 || basis <= 0 {
		return 0, invalid("invalid price or quantity")
	}
	num := new(big.Int).Mul(big.NewInt(quantity), big.NewInt(priceMicro))
	den := big.NewInt(basis)
	r.scale(num, den)
	rem := new(big.Int)
	num.QuoRem(num, den, rem)
	if rem.Sign() > 0 {
		num.Add(num, big.NewInt(1))
	}
	if !num.IsInt64() {
		return 0, fmt.Errorf("%w: amount exceeds int64", domain.ErrInvalidConfig)
	}
	return num.Int64(), nil
}

func parseRate(raw json.Number) (int64, error) {
	// Bound scale before parsing. The feeds quote positive decimals, never exponents.
	s := raw.String()
	if len(s) == 0 || len(s) > 20 || strings.ContainsAny(s, "eE+-") {
		return 0, errors.New("invalid USD/CNY decimal")
	}
	rate, ok := new(big.Rat).SetString(s)
	if !ok || rate.Cmp(big.NewRat(domain.FXMinPPM, domain.FXScale)) < 0 || rate.Cmp(big.NewRat(domain.FXMaxPPM, domain.FXScale)) > 0 {
		return 0, errors.New("USD/CNY rate outside configured limits")
	}
	rate.Mul(rate, big.NewRat(domain.FXScale, 1))
	rate.Add(rate, big.NewRat(1, 2))
	return new(big.Int).Quo(rate.Num(), rate.Denom()).Int64(), nil
}

func (s *FXService) fetch(ctx context.Context, url string) (domain.FXQuote, error) {
	var q domain.FXQuote
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return q, err
	}
	res, err := s.client.Do(req, egress.RequestOptions{Mode: domain.EgressDirect})
	if err != nil {
		return q, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return q, fmt.Errorf("FX HTTP status %d", res.StatusCode)
	}
	const maxSize = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil {
		return q, err
	}
	if len(raw) > maxSize {
		return q, errors.New("FX response too large")
	}
	var payload struct {
		Date, Base, Quote, Result string
		Rate                      json.Number
		Updated                   int64  `json:"time_last_update_unix"`
		Code                      string `json:"base_code"`
		Rates                     map[string]json.Number
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return q, err
	}
	q.FetchedAt = s.now().UTC()
	if url == primaryFX {
		if payload.Base != "USD" || payload.Quote != "CNY" {
			return q, errors.New("unexpected FX currency pair")
		}
		q.Source = "frankfurter:ECB"
		q.QuotedAt, err = time.Parse(time.DateOnly, payload.Date)
		if err != nil {
			return q, err
		}
	} else {
		if payload.Result != "success" || payload.Code != "USD" || payload.Updated <= 0 {
			return q, errors.New("invalid fallback FX response")
		}
		q.Source = "open.er-api.com"
		q.QuotedAt = time.Unix(payload.Updated, 0).UTC()
		payload.Rate = payload.Rates["CNY"]
	}
	q.RatePPM, err = parseRate(payload.Rate)
	if err != nil {
		return q, err
	}
	if err = q.Validate(); err != nil {
		return q, err
	}
	if q.Stale(q.FetchedAt) {
		return q, errors.New("stale FX quote")
	}
	return q, nil
}

func (s *FXService) Sync(ctx context.Context, a domain.Actor) (domain.FXQuote, error) {
	q, err := s.fetch(ctx, primaryFX)
	if err != nil {
		if ctx.Err() != nil {
			return q, ctx.Err()
		}
		s.logger.Warn("primary FX unavailable, trying secondary", "error", err)
		fallback, other := s.fetch(ctx, secondaryFX)
		if other != nil {
			return domain.FXQuote{}, errors.Join(err, other)
		}
		q = fallback
	}
	prev, err := s.store.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.FXQuote{}, err
	}
	if prev.QuotedAt.After(q.QuotedAt) {
		return prev, nil
	}
	return s.store.RecordFX(ctx, a, q)
}

// Run only makes outbound requests on installations that enabled FX sync.
func (s *FXService) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			cfg, err := s.store.CommerceSettings(ctx)
			if err == nil && cfg.SyncFX {
				_, err = s.Sync(ctx, domain.Actor{UserID: "system"})
			}
			if err != nil && ctx.Err() == nil {
				s.logger.Error("FX refresh failed, retaining last verified quote", "error", err)
			}
			timer.Reset(SyncInterval)
		}
	}
}
