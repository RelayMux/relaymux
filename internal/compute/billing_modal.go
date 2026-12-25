package compute

import "github.com/RelayMux/relaymux/internal/domain"

func checkedWorkspaceBill(reply runnerResponse, workspace, period string) (domain.ComputeBillingPeriodSnapshot, error) {
	if reply.Billing == nil || reply.Billing.BillingAccountID != workspace || reply.Billing.Period != period {
		return domain.ComputeBillingPeriodSnapshot{}, errBillingPayload
	}
	return *reply.Billing, nil
}
