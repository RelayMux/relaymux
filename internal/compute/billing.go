package compute

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

var (
	errBillingPayload    = errors.New("invalid platform billing response")
	errBillingPermission = errors.New("platform billing permission denied")
)

type computeBillingDriver interface {
	readComputeBill(context.Context, DriverContext, time.Time, time.Time) (domain.ComputeBillingPeriodSnapshot, error)
}

func (s *Service) SyncComputeBilling(ctx context.Context, actor domain.Actor, id, period string) error {
	if !s.Enabled() {
		return domain.ErrComputeDisabled
	}
	now := s.nowFn().UTC()
	month, err := domain.ComputeBillingMonth(period, now)
	if err != nil {
		return err
	}
	conn, err := s.store.GetComputeConnection(ctx, id, false)
	if err != nil {
		return err
	}
	registered, _ := s.registry.Get(conn.Driver)
	biller, ok := registered.(computeBillingDriver)
	if !ok {
		return domain.ErrUnsupportedAction
	}
	sample := domain.ComputeBillingPeriodSnapshot{}
	bound, dc, _, readErr := s.resolveDriverContext(ctx, id)
	if readErr == nil {
		conn = bound
		sample, readErr = biller.readComputeBill(ctx, dc, month, now)
	}
	if readErr == nil {
		readErr = prepareBillingBreakdown(&sample)
	}
	sample.Driver, sample.Period = conn.Driver, period
	sample.IsCurrentPeriod = now.Format("2006-01") == period
	sample.LastAttemptAt = &now
	if readErr != nil {
		sample.SyncState, sample.LastError = domain.BillingFailed, billingErrorMessage(readErr)
		sample.Summary, sample.Resources, sample.LastSyncedAt = nil, nil, nil
		sample.DetailStatus = domain.BillingDetailError
		if !domain.ValidComputeBillingID(sample.BillingAccountID) {
			sample.BillingAccountID = ""
		}
	} else {
		finished := s.nowFn().UTC()
		sample.SyncState, sample.LastSyncedAt = domain.BillingSynced, &finished
	}
	// Persist an interrupted attempt even if the Admin page disconnected.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.store.SaveComputeBilling(writeCtx, actor, conn, sample)
}

func billingErrorMessage(err error) string {
	var status resourceHTTPError
	switch {
	case errors.Is(err, domain.ErrEgressBlocked), ControlErrorCategory(err) == "proxy":
		return "The connection's required proxy is unavailable."
	case errors.Is(err, errBillingPayload), ControlErrorCategory(err) == "billing_payload":
		return "The platform returned invalid billing data."
	case errors.Is(err, context.DeadlineExceeded), ControlErrorCategory(err) == "billing_timeout":
		return "The platform billing service did not recover within its retry window."
	case errors.Is(err, context.Canceled):
		return "The billing request was interrupted."
	case billingPermission(err), errors.Is(err, errBillingPermission):
		return "This credential cannot read the account billing summary."
	case errors.Is(err, domain.ErrInvalidConfig),
		errors.As(err, &status) && status == http.StatusUnauthorized, ControlErrorCategory(err) == "auth":
		return "Check the platform connection and its billing credentials."
	case ControlErrorCategory(err) == "environment":
		return "The token does not match the bound workspace and environment."
	case ControlErrorCategory(err) == "launcher":
		return "The local compute launcher is unavailable."
	default:
		return "The platform billing request failed."
	}
}

func prepareBillingBreakdown(snapshot *domain.ComputeBillingPeriodSnapshot) error {
	if !domain.ValidComputeBillingID(snapshot.BillingAccountID) || snapshot.Summary == nil ||
		snapshot.Summary.Currency != domain.USD || snapshot.Summary.MeteredMicro < 0 ||
		(snapshot.Summary.AmountBasis != domain.BillingMetered && snapshot.Summary.AmountBasis != domain.BillingAdjusted) {
		return errBillingPayload
	}
	switch snapshot.DetailStatus {
	case domain.BillingDetailAvailable, domain.BillingDetailNoPermission, domain.BillingDetailUnavailable:
	default:
		return errBillingPayload
	}
	var reported int64
	for _, item := range snapshot.Resources {
		if item.MeteredMicro < 0 || reported > math.MaxInt64-item.MeteredMicro {
			return errBillingPayload
		}
		reported += item.MeteredMicro
	}
	if remaining := snapshot.Summary.MeteredMicro - reported; remaining > 0 {
		snapshot.Resources = append(snapshot.Resources, domain.ComputeBillingResourceItem{
			ResourceKind: "unattributed", MeteredMicro: remaining,
		})
	}
	return nil
}

type ComputeBillingAllocation struct {
	DetailStatus string `json:"detail_status"`
	MeteredMicro *int64 `json:"metered_micro,string,omitempty"`
}

type ComputeBillingOverview struct {
	Period      string                                         `json:"period"`
	Accounts    []domain.ComputeBillingPeriodSnapshot          `json:"accounts"`
	Connections map[string]domain.ComputeBillingPeriodSnapshot `json:"connections"`
	Deployments map[string]ComputeBillingAllocation            `json:"deployments"`
	Leases      map[string]ComputeBillingAllocation            `json:"leases"`
}

func (s *Service) ComputeBillingConnections(ctx context.Context, period string, conns []domain.ComputeConnection) (
	map[string]domain.ComputeBillingPeriodSnapshot, error,
) {
	if _, err := domain.ComputeBillingMonth(period, s.nowFn().UTC()); err != nil {
		return nil, err
	}
	bills, err := s.store.ComputeBillingSnapshots(ctx, period, conns)
	if err != nil {
		return nil, err
	}
	for id, bill := range bills {
		bill.IsCurrentPeriod = s.nowFn().UTC().Format("2006-01") == period
		if bill.IsCurrentPeriod {
			bill.Settled = false
		}
		bills[id] = bill
	}
	return bills, nil
}

func (s *Service) ComputeBillingOverview(ctx context.Context, period string) (ComputeBillingOverview, error) {
	conns, err := s.store.ListComputeConnections(ctx)
	if err != nil {
		return ComputeBillingOverview{}, err
	}
	deps, err := s.store.ListComputeDeployments(ctx)
	if err != nil {
		return ComputeBillingOverview{}, err
	}
	return s.ComputeBillingAllocations(ctx, period, conns, deps)
}

type billingAccountKey struct {
	driver domain.ComputeDriverType
	id     string
}

type billingResourceKey struct {
	account billingAccountKey
	kind    string
	env     string
	id      string
}

type billingOwner struct {
	deployment string
	lease      string
}

func billingGroup(bill domain.ComputeBillingPeriodSnapshot) billingAccountKey {
	return billingAccountKey{bill.Driver, bill.BillingAccountID}
}

func (s *Service) ComputeBillingAllocations(ctx context.Context, period string, conns []domain.ComputeConnection,
	deps []domain.ComputeDeployment,
) (ComputeBillingOverview, error) {
	snapshots, err := s.ComputeBillingConnections(ctx, period, conns)
	if err != nil {
		return ComputeBillingOverview{}, err
	}
	leases, err := s.store.ResourceLeases(ctx)
	if err != nil {
		return ComputeBillingOverview{}, err
	}
	return allocateComputeBills(period, conns, deps, leases, snapshots), nil
}

func allocateComputeBills(period string, conns []domain.ComputeConnection, deps []domain.ComputeDeployment, leases []domain.ResourceLease,
	snapshots map[string]domain.ComputeBillingPeriodSnapshot,
) ComputeBillingOverview {
	out := ComputeBillingOverview{Period: period, Accounts: []domain.ComputeBillingPeriodSnapshot{},
		Connections: make(map[string]domain.ComputeBillingPeriodSnapshot), Deployments: make(map[string]ComputeBillingAllocation),
		Leases: make(map[string]ComputeBillingAllocation)}
	accounts := make(map[billingAccountKey]domain.ComputeBillingPeriodSnapshot)
	connectionByID := make(map[string]domain.ComputeConnection, len(conns))
	for _, conn := range conns {
		connectionByID[conn.ID] = conn
		bill, found := snapshots[conn.ID]
		if !found {
			continue
		}
		if bill.Summary != nil {
			group := billingGroup(bill)
			prior, exists := accounts[group]
			if !exists || bill.LastAttemptAt != nil && (prior.LastAttemptAt == nil || bill.LastAttemptAt.After(*prior.LastAttemptAt)) {
				accounts[group] = bill
			}
		}
		bill.Resources = nil
		out.Connections[conn.ID] = bill
	}
	owners := make(map[billingResourceKey][]billingOwner)
	podDeployments := make(map[[2]string][]string)
	for _, dep := range deps {
		bill, exists := snapshots[dep.ConnectionID]
		if !exists || dep.Driver != bill.Driver {
			continue
		}
		out.Deployments[dep.ID] = ComputeBillingAllocation{DetailStatus: missingBillingDetail(bill.DetailStatus)}
		if dep.LeaseID != "" {
			pair := [2]string{dep.ConnectionID, dep.LeaseID}
			podDeployments[pair] = append(podDeployments[pair], dep.ID)
			continue
		}
		if bill.BillingAccountID == "" || dep.RemoteAppID == "" {
			continue
		}
		key := billingResourceKey{account: billingGroup(bill), kind: "serverless", id: dep.RemoteAppID}
		conn := connectionByID[dep.ConnectionID]
		if conn.WorkspaceID != "" {
			// Older deployments may have stored the app name in remote_app_id.
			if conn.EnvironmentName == "" || dep.RemoteAppID == dep.AppName {
				continue
			}
			key.kind, key.env = "app", conn.EnvironmentName
		}
		owners[key] = append(owners[key], billingOwner{deployment: dep.ID})
	}
	for _, lease := range leases {
		bill, exists := snapshots[lease.ConnectionID]
		if !exists || lease.Target.Driver != bill.Driver {
			continue
		}
		out.Leases[lease.ID] = ComputeBillingAllocation{DetailStatus: missingBillingDetail(bill.DetailStatus)}
		if bill.BillingAccountID == "" || lease.RemoteID == "" {
			continue
		}
		key := billingResourceKey{account: billingGroup(bill), kind: "pod", id: lease.RemoteID}
		owner := billingOwner{lease: lease.ID}
		if matches := podDeployments[[2]string{lease.ConnectionID, lease.ID}]; len(matches) == 1 {
			owner.deployment = matches[0]
		}
		owners[key] = append(owners[key], owner)
	}
	for group, bill := range accounts {
		out.Accounts = append(out.Accounts, bill)
		if bill.DetailStatus != domain.BillingDetailAvailable {
			continue
		}
		for _, item := range bill.Resources {
			key := billingResourceKey{account: group, kind: item.ResourceKind, env: item.Environment, id: item.ResourceID}
			matches := owners[key]
			if item.ResourceID == "" || len(matches) != 1 {
				continue
			}
			owner := matches[0]
			if owner.deployment != "" {
				addBillingAllocation(out.Deployments, owner.deployment, item.MeteredMicro)
			}
			if owner.lease != "" {
				addBillingAllocation(out.Leases, owner.lease, item.MeteredMicro)
			}
		}
	}
	sort.Slice(out.Accounts, func(i, j int) bool {
		a, b := out.Accounts[i], out.Accounts[j]
		if a.Driver != b.Driver {
			return a.Driver < b.Driver
		}
		return a.BillingAccountID < b.BillingAccountID
	})
	return out
}

func missingBillingDetail(status string) string {
	if status == domain.BillingDetailAvailable {
		return domain.BillingDetailUnavailable
	}
	return status
}

func addBillingAllocation(allocations map[string]ComputeBillingAllocation, id string, amount int64) {
	value := allocations[id]
	if value.DetailStatus == domain.BillingDetailError {
		return
	}
	if value.MeteredMicro != nil {
		if *value.MeteredMicro > math.MaxInt64-amount {
			allocations[id] = ComputeBillingAllocation{DetailStatus: domain.BillingDetailError}
			return
		}
		amount += *value.MeteredMicro
	}
	allocations[id] = ComputeBillingAllocation{DetailStatus: domain.BillingDetailAvailable, MeteredMicro: &amount}
}
