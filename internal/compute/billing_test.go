package compute

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func TestRunpodBillingRetryAndExactAmounts(t *testing.T) {
	now := time.Date(2026, 6, 20, 5, 0, 0, 0, time.UTC)
	month := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	calls := make(map[string]int)
	driver := &RunpodDriver{billingRetry: billingRetry{window: time.Second, delay: time.Millisecond}}
	driver.transport = func(req *http.Request, opts egress.RequestOptions) (*http.Response, error) {
		if req.Method != "GET" || opts.Mode != domain.EgressProxyRequired ||
			req.Header.Get("Authorization") != "Bearer fixture-billing-key" {
			t.Fatal("billing did not use the selected connection policy")
		}
		path := req.URL.Path
		calls[path]++
		if strings.HasPrefix(path, "/v2/billing") && (req.URL.Query().Get("startTime") != month.Format(time.RFC3339) ||
			req.URL.Query().Get("endTime") != now.Format(time.RFC3339) || req.URL.Query().Get("bucketSize") != "month") {
			t.Fatal("incorrect monthly query window")
		}
		code, raw := 200, ""
		switch path {
		case "/v2/account":
			raw = `{"id":"user-example"}`
		case "/v2/organization":
			raw = `{"id":"org-fixture"}`
		case "/v2/billing":
			if calls[path] == 1 {
				code = 503
			} else {
				raw = `{"metadata":{"totals":{"totalAmount":0.300001,"storageStandardAmount":0.1}}}`
			}
		case "/v2/billing/pods":
			raw = `{"records":[{"podId":"pod-fixture","totalAmount":0.0333339},{"podId":"pod-fixture","totalAmount":0.0666661}]}`
		case "/v2/billing/serverless":
			raw = `{"records":[{"serverlessId":"ep-fixture","totalAmount":0.1}]}`
		case "/v2/billing/endpoints":
			raw = `{"records":[{"totalAmount":0.000001}]}`
		default:
			t.Fatal("unexpected platform read")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(raw))}, nil
	}
	bill, err := driver.readComputeBill(t.Context(), DriverContext{Connection: domain.ComputeConnection{
		EgressMode: domain.EgressProxyRequired, CredentialJSON: `{"api_key":"fixture-billing-key"}`,
	}}, month, now)
	if err != nil || calls["/v2/billing"] != 2 || billingRetryWindow < 120*time.Second {
		t.Fatalf("retry failed: %v", err)
	}
	if err := prepareBillingBreakdown(&bill); err != nil {
		t.Fatal(err)
	}
	if bill.BillingAccountID != "org-fixture" || bill.Summary.MeteredMicro != 300001 || len(bill.Resources) != 3 ||
		bill.Resources[0].MeteredMicro != 100000 || bill.Resources[1].MeteredMicro != 100000 ||
		bill.Resources[2].ResourceKind != "unattributed" || bill.Resources[2].MeteredMicro != 100001 {
		t.Fatalf("incorrect exact totals or double counting: %+v", bill)
	}
	var tries int
	err = driver.billingRetry.run(t.Context(), func(context.Context) error {
		tries++
		return resourceHTTPError(http.StatusForbidden)
	})
	if !billingPermission(err) || tries != 1 {
		t.Fatalf("deterministic permission error retried: %d %v", tries, err)
	}
}

func TestComputeBillingAttributionRequiresUniqueResourceIdentity(t *testing.T) {
	conns := []domain.ComputeConnection{
		{ID: "one", Driver: domain.ComputeDriverModal, WorkspaceID: "ta-one", EnvironmentName: "staging"},
		{ID: "two", Driver: domain.ComputeDriverModal, WorkspaceID: "ta-one", EnvironmentName: "production"},
		{ID: "other", Driver: domain.ComputeDriverModal, WorkspaceID: "ta-other", EnvironmentName: "production"},
		{ID: "rp", Driver: domain.ComputeDriverRunpod},
		{ID: "rp-other", Driver: domain.ComputeDriverRunpod},
	}
	snapshots := make(map[string]domain.ComputeBillingPeriodSnapshot)
	for _, conn := range conns {
		bill := domain.ComputeBillingPeriodSnapshot{Driver: conn.Driver, BillingAccountID: conn.WorkspaceID,
			DetailStatus: domain.BillingDetailAvailable, Summary: &domain.ComputeBillingSummary{MeteredMicro: 101}}
		switch conn.ID {
		case "one", "two":
			bill.Resources = []domain.ComputeBillingResourceItem{
				{ResourceKind: "app", Environment: "production", ResourceID: "ap-fixture", MeteredMicro: 100},
				{ResourceKind: "app", Environment: "production", MeteredMicro: 1},
			}
		case "other":
			bill.DetailStatus = domain.BillingDetailNoPermission
		case "rp":
			bill.BillingAccountID = "user-fixture"
			bill.Resources = []domain.ComputeBillingResourceItem{{ResourceKind: "pod", ResourceID: "pod-fixture", MeteredMicro: 55}}
		case "rp-other":
			bill.BillingAccountID = "user-other"
		}
		snapshots[conn.ID] = bill
	}
	deps := []domain.ComputeDeployment{
		{ID: "right", ConnectionID: "two", Driver: domain.ComputeDriverModal, RemoteAppID: "ap-fixture"},
		{ID: "wrong-env", ConnectionID: "one", Driver: domain.ComputeDriverModal, RemoteAppID: "ap-fixture"},
		{ID: "wrong-account", ConnectionID: "other", Driver: domain.ComputeDriverModal, RemoteAppID: "ap-fixture"},
		{ID: "no-id", ConnectionID: "two", Driver: domain.ComputeDriverModal, AppName: "ap-fixture"},
		{ID: "legacy-name", ConnectionID: "two", Driver: domain.ComputeDriverModal, AppName: "ap-fixture", RemoteAppID: "ap-fixture"},
		{ID: "pod-app", ConnectionID: "rp", Driver: domain.ComputeDriverRunpod, LeaseID: "lease"},
		{ID: "other-app", ConnectionID: "rp-other", Driver: domain.ComputeDriverRunpod, LeaseID: "other-lease"},
	}
	leases := []domain.ResourceLease{
		{ID: "lease", ConnectionID: "rp", RemoteID: "pod-fixture", Target: domain.DeploymentTarget{Driver: domain.ComputeDriverRunpod}},
		{ID: "other-lease", ConnectionID: "rp-other", RemoteID: "pod-fixture", Target: domain.DeploymentTarget{Driver: domain.ComputeDriverRunpod}},
	}
	view := allocateComputeBills("2026-06", conns, deps, leases, snapshots)
	if len(view.Accounts) != 4 || view.Deployments["right"].MeteredMicro == nil || *view.Deployments["right"].MeteredMicro != 100 ||
		view.Deployments["wrong-env"].MeteredMicro != nil || view.Deployments["no-id"].MeteredMicro != nil ||
		view.Deployments["legacy-name"].MeteredMicro != nil ||
		view.Deployments["wrong-account"].DetailStatus != domain.BillingDetailNoPermission ||
		view.Deployments["other-app"].MeteredMicro != nil || view.Leases["lease"].MeteredMicro == nil ||
		*view.Leases["lease"].MeteredMicro != 55 || view.Deployments["pod-app"].MeteredMicro == nil {
		t.Fatalf("invalid cross-connection attribution: %+v", view)
	}
	deps = append(deps, domain.ComputeDeployment{ID: "pod-app-shared", ConnectionID: "rp", Driver: domain.ComputeDriverRunpod, LeaseID: "lease"})
	view = allocateComputeBills("2026-06", conns, deps, leases, snapshots)
	if view.Deployments["pod-app"].MeteredMicro != nil || view.Deployments["pod-app-shared"].MeteredMicro != nil ||
		view.Leases["lease"].MeteredMicro == nil {
		t.Fatal("shared Pod bill was duplicated across deployments")
	}
}
