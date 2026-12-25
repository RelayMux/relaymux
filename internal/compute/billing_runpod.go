package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

const billingRetryWindow = 135 * time.Second

type billingRetry struct {
	window time.Duration
	delay  time.Duration
}

func (policy billingRetry) run(ctx context.Context, read func(context.Context) error) error {
	window, delay := policy.window, policy.delay
	if window <= 0 {
		window = billingRetryWindow
	}
	if delay <= 0 {
		delay = time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	for {
		err := read(ctx)
		if err == nil || !transientBillingError(err) {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			delay = min(10*time.Second, delay*2)
		}
	}
}

func transientBillingError(err error) bool {
	var status resourceHTTPError
	if errors.As(err, &status) {
		return status == http.StatusTooManyRequests || status >= 500 && status <= 599
	}
	var blocked *egress.BlockedError
	if errors.As(err, &blocked) {
		return blocked.Retryable
	}
	var network net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.As(err, &network) && network.Timeout()
}

func billingPermission(err error) bool {
	var status resourceHTTPError
	return errors.As(err, &status) && status == http.StatusForbidden
}

// Metered decimals are summed before rounding up a partial procurement micro-unit.
func billingRat(amount json.Number) (*big.Rat, error) {
	raw := amount.String()
	if len(raw) > 64 {
		return nil, errBillingPayload
	}
	if pos := strings.IndexAny(raw, "eE"); pos >= 0 {
		power, err := strconv.Atoi(raw[pos+1:])
		if err != nil || power < -60 || power > 12 {
			return nil, errBillingPayload
		}
	}
	q, ok := new(big.Rat).SetString(raw)
	if !ok || q.Sign() < 0 {
		return nil, errBillingPayload
	}
	return q, nil
}

func billingMicros(amount *big.Rat) (int64, error) {
	q := new(big.Rat).Mul(amount, big.NewRat(1_000_000, 1))
	n := new(big.Int).Quo(q.Num(), q.Denom())
	if !q.IsInt() {
		n.Add(n, big.NewInt(1))
	}
	if !n.IsInt64() {
		return 0, errBillingPayload
	}
	return n.Int64(), nil
}

type usageBillingReply struct {
	Metadata struct {
		Totals map[string]json.Number `json:"totals"`
	} `json:"metadata"`
	Records []struct {
		PodID       string      `json:"podId"`
		ServerID    string      `json:"serverlessId"`
		TotalAmount json.Number `json:"totalAmount"`
	} `json:"records"`
}

func (r usageBillingReply) totalMicro() (int64, error) {
	q, err := billingRat(r.Metadata.Totals["totalAmount"])
	if err != nil {
		return 0, err
	}
	return billingMicros(q)
}

type billingReader func(ctx context.Context, path string, out any) error

func readUsageBilling(ctx context.Context, month, now time.Time, read billingReader) (domain.ComputeBillingPeriodSnapshot, error) {
	var out domain.ComputeBillingPeriodSnapshot
	var account struct {
		ID string `json:"id"`
	}
	if err := read(ctx, "account", &account); err != nil {
		return out, err
	}
	// For organization-scoped keys the account endpoint identifies the member.
	// The organization ID identifies the shared bill.
	var organization struct {
		ID string `json:"id"`
	}
	if err := read(ctx, "organization", &organization); err == nil {
		account.ID = organization.ID
	} else if !errors.Is(err, rpAbsent) {
		return out, err
	}
	if !domain.ValidComputeBillingID(account.ID) {
		return out, errBillingPayload
	}
	out.BillingAccountID = account.ID
	end := month.AddDate(0, 1, 0)
	if now.Before(end) {
		end = now
	}
	query := "?" + (url.Values{
		"startTime": {month.Format(time.RFC3339)}, "endTime": {end.Format(time.RFC3339Nano)}, "bucketSize": {"month"},
	}).Encode()
	var aggregate usageBillingReply
	if err := read(ctx, "billing"+query, &aggregate); err != nil {
		return out, err
	}
	total, err := aggregate.totalMicro()
	if err != nil {
		return out, err
	}
	out.Summary = &domain.ComputeBillingSummary{
		AmountBasis: domain.BillingMetered, Currency: domain.USD, MeteredMicro: total, AdjustedMicro: total,
	}
	for kind, raw := range aggregate.Metadata.Totals {
		if kind == "totalAmount" || !domain.ValidComputeBillingID(kind) {
			continue
		}
		value, err := billingRat(raw)
		if err != nil {
			return out, err
		}
		micro, err := billingMicros(value)
		if err != nil {
			return out, err
		}
		if micro != 0 {
			out.Summary.BreakdownMicro = append(out.Summary.BreakdownMicro, domain.ComputeBillingBreakdown{Kind: kind, Micro: micro})
		}
	}
	sort.Slice(out.Summary.BreakdownMicro, func(i, j int) bool { return out.Summary.BreakdownMicro[i].Kind < out.Summary.BreakdownMicro[j].Kind })

	out.DetailStatus = domain.BillingDetailAvailable
	for _, report := range []struct{ path, kind string }{
		{"billing/pods", "pod"}, {"billing/serverless", "serverless"}, {"billing/endpoints", ""},
	} {
		var reply usageBillingReply
		if err := read(ctx, report.path+query, &reply); err != nil {
			if report.kind == "" && (billingPermission(err) || errors.Is(err, rpAbsent)) {
				continue
			}
			if billingPermission(err) {
				out.Resources, out.DetailStatus = nil, domain.BillingDetailNoPermission
				return out, nil
			}
			if errors.Is(err, rpAbsent) {
				out.Resources, out.DetailStatus = nil, domain.BillingDetailUnavailable
				return out, nil
			}
			return out, err
		}
		items, err := reply.resources(report.kind)
		if err != nil {
			return out, err
		}
		out.Resources = append(out.Resources, items...)
	}
	return out, nil
}

func (r usageBillingReply) resources(kind string) ([]domain.ComputeBillingResourceItem, error) {
	if r.Records == nil {
		return nil, errBillingPayload
	}
	if kind == "" {
		// Public endpoint totals are already in the account total, without endpoint IDs.
		return nil, nil
	}
	totals := make(map[string]*big.Rat)
	for _, row := range r.Records {
		id := row.PodID
		if kind == "serverless" {
			id = row.ServerID
		}
		if id != "" && !domain.ValidComputeBillingID(id) {
			return nil, fmt.Errorf("%w: invalid resource ID", errBillingPayload)
		}
		q, err := billingRat(row.TotalAmount)
		if err != nil {
			return nil, err
		}
		if totals[id] == nil {
			totals[id] = q
		} else {
			totals[id].Add(totals[id], q)
		}
	}
	out := make([]domain.ComputeBillingResourceItem, 0, len(totals))
	for id, q := range totals {
		micro, err := billingMicros(q)
		if err != nil {
			return nil, err
		}
		item := domain.ComputeBillingResourceItem{ResourceKind: kind, ResourceID: id, MeteredMicro: micro}
		if id == "" {
			item.ResourceKind = "unattributed"
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ResourceID < out[j].ResourceID })
	return out, nil
}
