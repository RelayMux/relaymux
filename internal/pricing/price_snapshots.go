package pricing

import (
	"encoding/json"

	"github.com/RelayMux/relaymux/internal/domain"
)

type purchaseReference struct {
	MultiplierPPM    int64          `json:"multiplier_ppm,string"`
	ReferenceID      string         `json:"reference_id,omitempty"`
	ContractRevision int64          `json:"contract_revision,omitempty"`
	PlanRevision     int64          `json:"plan_revision"`
	FX               domain.FXQuote `json:"fx"`
}

type purchaseSnapshot struct {
	Version  int               `json:"v"`
	Purchase Purchase          `json:"purchase"`
	Ref      purchaseReference `json:"reference"`
}

func (p PriceContext) SupplierAttempt(requestID string, number int, route domain.ModelRoute) (domain.SupplierAttempt, *Purchase, error) {
	attempt := domain.SupplierAttempt{RequestID: requestID, Attempt: number, RouteID: route.ID,
		ProviderID: route.ProviderID, Revision: route.CostRevision, Snapshot: route.CostSpecJSON}
	if !p.HasPurchase(route) {
		return attempt, nil, nil
	}
	cost, err := p.Purchase(route)
	if err != nil {
		return attempt, nil, err
	}
	raw, err := cost.Snapshot()
	if err != nil {
		return attempt, nil, err
	}
	attempt.Snapshot, attempt.Currency, attempt.FXID, attempt.RatePPM = string(raw), cost.Currency, cost.FXID, cost.Rate
	return attempt, &cost, nil
}

func (p Purchase) Snapshot() ([]byte, error) {
	if p.reference == nil {
		return json.Marshal(p)
	}
	return json.Marshal(purchaseSnapshot{Version: 2, Purchase: p, Ref: *p.reference})
}

func DecodePurchaseSnapshot(raw string) (Purchase, error) {
	var p Purchase
	var version struct {
		V int `json:"v"`
	}
	if err := json.Unmarshal([]byte(raw), &version); err != nil {
		return p, err
	}
	switch version.V {
	case 1:
		if err := decodeSpec(raw, &p); err != nil {
			return p, err
		}
	case 2:
		var snap purchaseSnapshot
		if err := decodeSpec(raw, &snap); err != nil {
			return p, err
		}
		if snap.Ref.PlanRevision <= 0 || snap.Ref.MultiplierPPM <= 0 {
			return p, invalid("invalid procurement snapshot revision or multiplier")
		}
		p = snap.Purchase
		p.reference = &snap.Ref
	default:
		return p, invalid("unsupported procurement snapshot version")
	}
	if p.Version != 1 || !p.Currency.Valid() || !p.Base.Valid() {
		return p, invalid("invalid currencies or version in procurement snapshot")
	}
	return p, nil
}

type retailSnapshot struct {
	Version      int             `json:"v"`
	PlanRevision int64           `json:"plan_revision"`
	ReferenceID  string          `json:"reference_id,omitempty"`
	Currency     domain.Currency `json:"currency"`
	Multiplier   int64           `json:"multiplier_ppm,string"`
	Book         Book            `json:"book"`
}

func (p PriceContext) RetailSnapshot(selected Book) (string, error) {
	if p.plan == nil {
		raw, err := json.Marshal(selected)
		return string(raw), err
	}
	raw, err := json.Marshal(retailSnapshot{Version: 2, PlanRevision: p.PlanRevision, ReferenceID: p.plan.RetailReference,
		Currency: p.Cfg.BaseCurrency, Multiplier: p.plan.RetailPPM, Book: selected})
	return string(raw), err
}

func DecodeRetailSnapshot(raw string) (Book, error) {
	var version struct {
		V int `json:"v"`
	}
	var book Book
	if err := json.Unmarshal([]byte(raw), &version); err != nil {
		return book, err
	}
	switch version.V {
	case 1:
		if err := decodeSpec(raw, &book); err != nil {
			return book, err
		}
	case 2:
		var snap retailSnapshot
		if err := decodeSpec(raw, &snap); err != nil {
			return book, err
		}
		if snap.Currency != domain.USD || snap.PlanRevision <= 0 || snap.Multiplier <= 0 {
			return book, invalid("invalid USD retail snapshot")
		}
		book = snap.Book
	default:
		return book, invalid("unsupported retail snapshot version")
	}
	return book, book.Validate()
}
